/* SchLayout live EasyEDA Pro schematic capture & netlist equivalence module.
 * Shared identically by extension/iframe/index.html and automated LCEDA-Pro headless verification.
 */
(function (root) {
  function isFiniteNum(v) {
    return typeof v === 'number' && Number.isFinite(v);
  }

  function normalizeBBox(raw) {
    if (!raw || typeof raw !== 'object') return null;
    const minX = Number(raw.minX ?? raw.x1);
    const minY = Number(raw.minY ?? raw.y1);
    const maxX = Number(raw.maxX ?? raw.x2);
    const maxY = Number(raw.maxY ?? raw.y2);
    if (![minX, minY, maxX, maxY].every(isFiniteNum)) return null;
    if (maxX < minX || maxY < minY) return null;
    return { minX, minY, maxX, maxY };
  }

  function flattenWireLine(rawLine) {
    if (!Array.isArray(rawLine)) return [];
    const out = [];
    const walk = (arr) => {
      for (const item of arr) {
        if (Array.isArray(item)) walk(item);
        else if (typeof item === 'number' && Number.isFinite(item)) out.push(item);
      }
    };
    walk(rawLine);
    return out;
  }

  async function captureNetlistPinMap(eda) {
    const byDesig = new Map();
    const allNets = new Set();
    const pinNetPairs = {};
    if (!eda || !eda.sch_ManufactureData || typeof eda.sch_ManufactureData.getNetlistFile !== 'function') {
      return { available: false, byDesig, allNets, pinNetPairs, error: 'getNetlistFile unavailable' };
    }
    try {
      const file = await eda.sch_ManufactureData.getNetlistFile();
      if (!file) return { available: false, byDesig, allNets, pinNetPairs, error: 'getNetlistFile returned empty' };
      const text = typeof file === 'string' ? file : await file.text();
      const parsed = JSON.parse(text);
      const comps = parsed && parsed.components ? parsed.components : {};
      const entries = Array.isArray(comps) ? comps : Object.values(comps);
      for (const comp of entries) {
        if (!comp || typeof comp !== 'object') continue;
        const props = comp.props || comp;
        const desig = String(props.Designator || props.designator || comp.designator || '').trim();
        const pinMap = comp.pinInfoMap || comp.pins || {};
        if (!desig) continue;
        let m = byDesig.get(desig.toUpperCase());
        if (!m) {
          m = new Map();
          byDesig.set(desig.toUpperCase(), m);
        }
        const pinEntries = Array.isArray(pinMap) ? pinMap : Object.entries(pinMap);
        for (const item of pinEntries) {
          let pinNum = '';
          let net = '';
          if (Array.isArray(item)) {
            const [k, v] = item;
            pinNum = String((v && (v.number || v.pinNumber)) || k || '').trim();
            net = String((v && v.net) || '').trim();
          } else if (item && typeof item === 'object') {
            pinNum = String(item.number || item.pinNumber || '').trim();
            net = String(item.net || '').trim();
          }
          if (!pinNum || !net) continue;
          m.set(pinNum, net);
          allNets.add(net);
          pinNetPairs[`${desig.toUpperCase()}:${pinNum}`] = net;
        }
      }
      return { available: true, byDesig, allNets, pinNetPairs };
    } catch (err) {
      return { available: false, byDesig, allNets, pinNetPairs, error: String(err && err.message ? err.message : err) };
    }
  }

  // Group pins into equivalence classes (sets of connected pins) so renamed
  // auto-generated nets (e.g. $1N1 -> NET_EN_1) are proven electrically equal.
  function diffNetlists(beforePairs, afterPairs) {
    const groupsOf = (pairs) => {
      const byNet = new Map();
      for (const [pinRef, net] of Object.entries(pairs || {})) {
        if (!net) continue;
        let arr = byNet.get(net);
        if (!arr) {
          arr = [];
          byNet.set(net, arr);
        }
        arr.push(pinRef);
      }
      const sets = new Map();
      for (const [net, pins] of byNet.entries()) {
        pins.sort();
        sets.set(pins.join(','), { net, pins });
      }
      return { byNet, sets };
    };

    const isAutoNet = (n) => /^\$?\d*N\d+$/i.test(n) || /^SCH_NET_\d+$/i.test(n) || /^N_\d+$/i.test(n);
    const b = groupsOf(beforePairs);
    const a = groupsOf(afterPairs);

    const missingGroups = [];
    const extraGroups = [];
    const renamedNets = [];

    for (const [sig, info] of b.sets.entries()) {
      const afterInfo = a.sets.get(sig);
      if (!afterInfo) {
        missingGroups.push({ net: info.net, pins: info.pins });
      } else if (afterInfo.net !== info.net) {
        if (!isAutoNet(info.net) && !isAutoNet(afterInfo.net)) {
          // Explicit user-named net changed name: record as warning/mismatch
          renamedNets.push({ from: info.net, to: afterInfo.net, pins: info.pins, explicitMismatch: true });
        } else {
          renamedNets.push({ from: info.net, to: afterInfo.net, pins: info.pins, explicitMismatch: false });
        }
      }
    }
    for (const [sig, info] of a.sets.entries()) {
      if (!b.sets.has(sig)) {
        extraGroups.push({ net: info.net, pins: info.pins });
      }
    }

    const explicitMismatches = renamedNets.filter(r => r.explicitMismatch);
    const equivalent = missingGroups.length === 0 && extraGroups.length === 0 && explicitMismatches.length === 0;
    return {
      equivalent,
      pinCountBefore: Object.keys(beforePairs || {}).length,
      pinCountAfter: Object.keys(afterPairs || {}).length,
      groupCountBefore: b.sets.size,
      groupCountAfter: a.sets.size,
      missingGroups,
      extraGroups,
      renamedNets,
    };
  }

  async function captureActiveSheetScene(eda) {
    if (!eda || !eda.sch_PrimitiveComponent || !eda.sch_PrimitiveWire) {
      throw new Error('EasyEDA schematic APIs are unavailable on the current page.');
    }
    let projectName = 'live-sheet';
    try {
      const info = await eda.dmt_Project.getCurrentProjectInfo();
      if (info && info.friendlyName) projectName = String(info.friendlyName);
    } catch {}

    const [rawComps, rawWires, netlist] = await Promise.all([
      eda.sch_PrimitiveComponent.getAll(undefined, false),
      eda.sch_PrimitiveWire.getAll(),
      captureNetlistPinMap(eda),
    ]);

    const components = [];
    for (const c of Array.isArray(rawComps) ? rawComps : []) {
      const pid = String(c.getState_PrimitiveId ? c.getState_PrimitiveId() : '');
      if (!pid) continue;
      const ctype = String(c.getState_ComponentType ? c.getState_ComponentType() : 'part');
      const des = String(c.getState_Designator ? (c.getState_Designator() || '') : '');
      const x = Number(c.getState_X ? c.getState_X() : 0);
      const y = Number(c.getState_Y ? c.getState_Y() : 0);
      const rot = Number(c.getState_Rotation ? c.getState_Rotation() : 0);
      const net = String(c.getState_Net ? (c.getState_Net() || '') : '');

      let bbox = null;
      try {
        if (eda.sch_Primitive && typeof eda.sch_Primitive.getPrimitivesBBox === 'function') {
          bbox = normalizeBBox(await eda.sch_Primitive.getPrimitivesBBox([pid]));
        }
      } catch {}

      const pins = [];
      let pinsAvailable = true;
      if (ctype === 'part' || ctype === 'short_circuit') {
        try {
          const ps = await eda.sch_PrimitiveComponent.getAllPinsByPrimitiveId(pid);
          const desMap = des ? netlist.byDesig.get(des.toUpperCase()) : null;
          for (const p of Array.isArray(ps) ? ps : []) {
            const pnum = String(p.getState_PinNumber ? p.getState_PinNumber() : '');
            const px = Number(p.getState_X ? p.getState_X() : 0);
            const py = Number(p.getState_Y ? p.getState_Y() : 0);
            const pnet = (desMap && desMap.get(pnum)) || String(p.getState_Net ? (p.getState_Net() || '') : '');
            pins.push({ pinNumber: pnum, x: px, y: py, net: pnet });
          }
        } catch {
          pinsAvailable = false;
        }
      }

      const rec = {
        primitiveId: pid,
        designator: des,
        componentType: ctype,
        net,
        x,
        y,
        rotation: rot,
        pinsAvailable,
        netlistAvailable: netlist.available,
        pins,
      };
      if (bbox) rec.bbox = bbox;
      components.push(rec);
    }

    const wires = [];
    for (const w of Array.isArray(rawWires) ? rawWires : []) {
      const pid = String(w.getState_PrimitiveId ? w.getState_PrimitiveId() : '');
      const line = flattenWireLine(w.getState_Line ? w.getState_Line() : []);
      const net = String(w.getState_Net ? (w.getState_Net() || '') : '');
      if (pid && line.length >= 4) {
        wires.push({ primitiveId: pid, line, net });
      }
    }

    return {
      scene: {
        schema: 'easyeda.sch.scene/v1',
        project: projectName,
        projectNets: Array.from(netlist.allNets).sort(),
        components,
        wires,
      },
      netlist,
    };
  }

  root.SchLayoutCapture = {
    captureNetlistPinMap,
    diffNetlists,
    captureActiveSheetScene,
  };
})(typeof globalThis !== 'undefined' ? globalThis : window);
