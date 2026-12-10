/* SchLayout deterministic canvas apply, netlist verification, and rollback module.
 * Executes MemberExec plans produced by schlayout.wasm over official eda.* APIs.
 */
(function (root) {
  const GRID = 5;
  const snap5 = (v) => Math.round(v / GRID) * GRID;
  const normRot = (r) => ((Math.round(r) % 360) + 360) % 360;
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  const NET_FLAG_KINDS = {
    power: 'Power',
    ground: 'Ground',
    analog_ground: 'AnalogGround',
    protective_ground: 'ProtectGround',
    protect_ground: 'ProtectGround',
  };
  const NET_PORT_KINDS = {
    net_port_in: 'IN',
    net_port_out: 'OUT',
    net_port_bi: 'BI',
  };

  let cachedRotationNegated = null;

  // Probe once whether this EasyEDA build stores createNetFlag/createNetPort
  // rotations negated (pass 90 -> getAll reads back 270).
  async function detectRotationNegation(eda) {
    if (cachedRotationNegated !== null) return cachedRotationNegated;
    try {
      const probe = await eda.sch_PrimitiveComponent.createNetFlag('Power', '__SCHLAYOUT_ROT_PROBE__', -9500, -9500, 90, false);
      if (!probe) return false;
      const pid = probe.getState_PrimitiveId && probe.getState_PrimitiveId();
      try {
        const all = (await eda.sch_PrimitiveComponent.getAll(undefined, false)) || [];
        const found = all.find((c) => c.getState_PrimitiveId && c.getState_PrimitiveId() === pid);
        const stored = found && found.getState_Rotation ? normRot(Number(found.getState_Rotation())) : 90;
        cachedRotationNegated = stored === 270;
      } finally {
        if (pid) {
          try { await eda.sch_PrimitiveComponent.delete([pid]); } catch {}
        }
      }
      return cachedRotationNegated;
    } catch {
      return false;
    }
  }

  function applyRotationCompensation(rot, negated) {
    const r = normRot(rot);
    return negated ? normRot(360 - r) : r;
  }

  // EasyEDA Pro creates NetPort/NetFlag Name attributes with valueVisible=null,
  // which can hide the net label on canvas/PNG export unless explicitly enabled.
  async function ensureMarkerNameVisible(eda, primitiveId) {
    if (!primitiveId || !eda.sch_PrimitiveAttribute || typeof eda.sch_PrimitiveAttribute.getAll !== 'function') return;
    try {
      const attrs = (await eda.sch_PrimitiveAttribute.getAll(primitiveId)) || [];
      for (const a of attrs) {
        const key = String(a.getState_Key ? a.getState_Key() : '');
        if (key === 'Name' || key === 'Net') {
          const aid = a.getState_PrimitiveId ? a.getState_PrimitiveId() : null;
          if (aid && typeof eda.sch_PrimitiveAttribute.modify === 'function') {
            await eda.sch_PrimitiveAttribute.modify(aid, { valueVisible: true });
          }
        }
      }
    } catch {}
  }

  function endpointFor(x, y, offset, dir) {
    const off = offset > 0 ? offset : 30;
    switch (dir) {
      case 'left': return { x: snap5(x - off), y: snap5(y) };
      case 'right': return { x: snap5(x + off), y: snap5(y) };
      case 'up': return { x: snap5(x), y: snap5(y + off) };
      case 'down': return { x: snap5(x), y: snap5(y - off) };
      default: return { x: snap5(x + off), y: snap5(y) };
    }
  }

  async function snapshotDocument(eda) {
    if (!eda || !eda.sys_FileManager || typeof eda.sys_FileManager.getDocumentSource !== 'function') {
      throw new Error('sys_FileManager.getDocumentSource is unavailable; refusing unguarded write.');
    }
    const source = await eda.sys_FileManager.getDocumentSource();
    if (!source || typeof source !== 'string') {
      throw new Error('Empty document source snapshot; refusing unguarded write.');
    }
    const netlist = await root.SchLayoutCapture.captureNetlistPinMap(eda);
    return {
      capturedAt: new Date().toISOString(),
      source,
      sourceBytes: source.length,
      netlist,
    };
  }

  async function waitConsistent(eda) {
    try {
      if (eda.sch_Document && typeof eda.sch_Document.waitForAllDocsConsistent === 'function') {
        await eda.sch_Document.waitForAllDocsConsistent({ timeoutMs: 15000 });
        return;
      }
    } catch {}
    await sleep(400);
  }

  async function rollbackDocument(eda, snapshot) {
    if (!snapshot || !snapshot.source) {
      throw new Error('No snapshot available to roll back.');
    }
    const ok = await eda.sys_FileManager.setDocumentSource(snapshot.source);
    await waitConsistent(eda);
    const afterNetlist = await root.SchLayoutCapture.captureNetlistPinMap(eda);
    const diff = root.SchLayoutCapture.diffNetlists(snapshot.netlist.pinNetPairs, afterNetlist.pinNetPairs);
    return { ok: ok !== false, netlistDiff: diff };
  }

  async function applyPlanToCanvas(eda, planResponse, options) {
    const opts = Object.assign({ drawFrames: true, autoRollbackOnMismatch: false }, options || {});
    if (!planResponse || !planResponse.plan || !planResponse.summary) {
      throw new Error('Missing planResponse.');
    }
    if (!planResponse.summary.applyReady) {
      throw new Error('Plan is not applyReady: ' + (planResponse.plan.applyRefusal || planResponse.summary.verdict));
    }
    const execList = planResponse.exec || [];
    if (!execList.length) {
      throw new Error('Plan contains zero exec instructions.');
    }

    // 1. Capture pre-write snapshot + baseline netlist
    const snapshot = await snapshotDocument(eda);
    const rotNegated = await detectRotationNegation(eda);

    const errors = [];
    let wiresDeleted = 0;
    let markersDeleted = 0;
    let movedCount = 0;
    let stubsCreated = 0;
    let framesCreated = 0;

    // 2. Sweep all wires & markers on the page (all parts on page are in plan because unzoned == 0)
    const liveWires = (await eda.sch_PrimitiveWire.getAll()) || [];
    const wireIds = liveWires.map((w) => w.getState_PrimitiveId && w.getState_PrimitiveId()).filter(Boolean);
    if (wireIds.length) {
      await eda.sch_PrimitiveWire.delete(wireIds);
      wiresDeleted = wireIds.length;
    }
    const liveComps = (await eda.sch_PrimitiveComponent.getAll(undefined, false)) || [];
    const markerIds = [];
    for (const c of liveComps) {
      const ct = String(c.getState_ComponentType ? c.getState_ComponentType() : '');
      if (ct === 'netflag' || ct === 'netport' || ct === 'netlabel') {
        const id = c.getState_PrimitiveId && c.getState_PrimitiveId();
        if (id) markerIds.push(id);
      }
    }
    if (markerIds.length) {
      await eda.sch_PrimitiveComponent.delete(markerIds);
      markersDeleted = markerIds.length;
    }

    // 3. Move & rotate planned components
    for (const m of execList) {
      try {
        if (m.rotate) {
          let chosenRot = normRot(m.origRot + 90);
          await eda.sch_PrimitiveComponent.modify(m.primitiveId, { rotation: chosenRot });
          let pins = (await eda.sch_PrimitiveComponent.getAllPinsByPrimitiveId(m.primitiveId)) || [];
          const upperTerm = (m.terms || []).find((t) => t.expectUpper);
          if (upperTerm && pins.length >= 2) {
            const targetPin = pins.find((p) => String(p.getState_PinNumber()) === String(upperTerm.pin));
            const maxY = Math.max(...pins.map((p) => Number(p.getState_Y())));
            if (targetPin && Number(targetPin.getState_Y()) < maxY - 1) {
              chosenRot = normRot(m.origRot + 270);
              await eda.sch_PrimitiveComponent.modify(m.primitiveId, { rotation: chosenRot });
              pins = (await eda.sch_PrimitiveComponent.getAllPinsByPrimitiveId(m.primitiveId)) || [];
            }
          }
          if (pins.length >= 2) {
            const midX = pins.reduce((s, p) => s + Number(p.getState_X()), 0) / pins.length;
            const midY = pins.reduce((s, p) => s + Number(p.getState_Y()), 0) / pins.length;
            const cur = await eda.sch_PrimitiveComponent.get(m.primitiveId);
            const curX = Number(cur.getState_X());
            const curY = Number(cur.getState_Y());
            await eda.sch_PrimitiveComponent.modify(m.primitiveId, {
              x: snap5(curX + (m.targetCx - midX)),
              y: snap5(curY + (m.targetCy - midY)),
              rotation: chosenRot,
            });
          }
        } else {
          await eda.sch_PrimitiveComponent.modify(m.primitiveId, {
            x: snap5(m.origX + m.dx),
            y: snap5(m.origY + m.dy),
          });
        }
        movedCount++;
      } catch (err) {
        errors.push(`move ${m.designator}: ${String(err && err.message ? err.message : err)}`);
      }
    }

    // 4. Re-read live pin coords and rebuild every planned stub + netflag/netport
    for (const m of execList) {
      let pins = [];
      try {
        pins = (await eda.sch_PrimitiveComponent.getAllPinsByPrimitiveId(m.primitiveId)) || [];
      } catch (err) {
        errors.push(`pins ${m.designator}: ${String(err)}`);
        continue;
      }
      const pinByNum = new Map();
      for (const p of pins) {
        pinByNum.set(String(p.getState_PinNumber()), {
          x: Number(p.getState_X()),
          y: Number(p.getState_Y()),
        });
      }
      for (const t of m.terms || []) {
        if (t.directWired) continue; // Routed as direct orthogonal wire below
        const pt = pinByNum.get(String(t.pin));
        if (!pt) {
          errors.push(`missing pin ${m.designator}:${t.pin}`);
          continue;
        }
        const px = snap5(pt.x);
        const py = snap5(pt.y);
        let line;
        let end;
        if (t.jog) {
          const via = endpointFor(px, py, 10, t.jog);
          end = endpointFor(via.x, via.y, t.offset || 30, t.dir);
          line = [px, py, via.x, via.y, end.x, end.y];
        } else {
          end = endpointFor(px, py, t.offset || 30, t.dir);
          line = [px, py, end.x, end.y];
        }
        try {
          const w = await eda.sch_PrimitiveWire.create(line);
          if (!w) throw new Error('wire.create returned empty');
          const appliedRot = applyRotationCompensation(Number(t.labelRot || 0), rotNegated);
          let created = null;
          if (t.kind in NET_FLAG_KINDS) {
            created = await eda.sch_PrimitiveComponent.createNetFlag(NET_FLAG_KINDS[t.kind], t.net, end.x, end.y, appliedRot, false);
          } else if (t.kind in NET_PORT_KINDS) {
            created = await eda.sch_PrimitiveComponent.createNetPort(NET_PORT_KINDS[t.kind], t.net, end.x, end.y, appliedRot, false);
          } else {
            created = await eda.sch_PrimitiveComponent.createNetPort('BI', t.net, end.x, end.y, appliedRot, false);
          }
          if (!created) throw new Error(`marker create returned empty (${t.kind} ${t.net})`);
          const cid = created.getState_PrimitiveId ? created.getState_PrimitiveId() : null;
          await ensureMarkerNameVisible(eda, cid);
          stubsCreated++;
        } catch (err) {
          errors.push(`stub ${m.designator}:${t.pin}(${t.net}): ${String(err && err.message ? err.message : err)}`);
        }
      }
    }

    // 4b. Create direct orthogonal wires & rigidly preserved array bus wires
    let directWiresCreated = 0;
    for (const dr of planResponse.directRoutes || []) {
      for (const poly of dr.polylines || []) {
        if (!Array.isArray(poly) || poly.length < 4) continue;
        try {
          const w = dr.preservedBus && dr.net
            ? await eda.sch_PrimitiveWire.create(poly, dr.net)
            : await eda.sch_PrimitiveWire.create(poly);
          if (w) directWiresCreated++;
        } catch (err) {
          errors.push(`direct wire ${dr.net}: ${String(err && err.message ? err.message : err)}`);
        }
      }
    }

    // 5. Optionally draw zone frames + titles
    const frameStyle = (planResponse.template && planResponse.template.zoneFrameStyle) || 'labeled-box';
    if (opts.drawFrames && frameStyle !== 'none' && eda.sch_PrimitiveRectangle && typeof eda.sch_PrimitiveRectangle.create === 'function') {
      const placed = (planResponse.plan.arrange && planResponse.plan.arrange.placed) || [];
      for (const p of placed) {
        try {
          const w = p.rect.maxX - p.rect.minX;
          const h = p.rect.maxY - p.rect.minY;
          await eda.sch_PrimitiveRectangle.create(p.rect.minX, p.rect.maxY, w, h, 4, 0, '#2563EB', 'none', 1, 1);
          if (eda.sch_PrimitiveText && typeof eda.sch_PrimitiveText.create === 'function') {
            await eda.sch_PrimitiveText.create(p.rect.minX + 6, p.rect.maxY - 14, p.name, 0, '#1D4ED8', null, 10, true);
          }
          framesCreated++;
        } catch (err) {
          errors.push(`frame ${p.name}: ${String(err && err.message ? err.message : err)}`);
        }
      }
    }

    // 6. Wait for consistent read model and verify netlist equivalence
    await waitConsistent(eda);
    const afterNetlist = await root.SchLayoutCapture.captureNetlistPinMap(eda);
    const netlistDiff = root.SchLayoutCapture.diffNetlists(snapshot.netlist.pinNetPairs, afterNetlist.pinNetPairs);

    let rolledBack = false;
    if (opts.autoRollbackOnMismatch && !netlistDiff.equivalent) {
      await rollbackDocument(eda, snapshot);
      rolledBack = true;
    }

    return {
      ok: errors.length === 0 && netlistDiff.equivalent,
      rotationNegated: rotNegated,
      snapshot,
      wiresDeleted,
      markersDeleted,
      movedCount,
      stubsCreated,
      directWiresCreated,
      framesCreated,
      netlistDiff,
      rolledBack,
      errors,
    };
  }

  root.SchLayoutApply = {
    detectRotationNegation,
    snapshotDocument,
    rollbackDocument,
    applyPlanToCanvas,
  };
})(typeof globalThis !== 'undefined' ? globalThis : window);
