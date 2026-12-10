<p align="center">
  <img src="docs/media/cover.png" alt="SchLayout — Chaotic Schematic to Clean Zoned Layout" width="100%" />
</p>

# SchLayout

**Deterministic Schematic Zoned Auto-Layout Engine (Go + WebAssembly + EasyEDA Pro `.eext`)**  
**确定性原理图智能分区重排引擎（纯 Go 求解内核 + WASM + 嘉立创 EDA 扩展）**

- **Live Zero-Backend Playground (WASM)**: https://zhoushoujianwork.github.io/schlayout/
- **Repository**: https://github.com/zhoushoujianwork/schlayout
- **Contest & Store Submission Kit**: [docs/contest-kit.md](docs/contest-kit.md)

SchLayout transforms messy, AI-generated, or reverse-engineered schematics into clean, engineer-readable zoned layouts with deterministic geometry, semantic SVG previews, and verified netlist equivalence.

## Visual Showcase (Real EasyEDA Pro Boards) / 真实案例前后对比

### 1. Official JLCEDA AI 4-Layer Badge (294 Parts · A2 · `238–294 ms` · 9 Zones · 48 Preserved Matrix Buses · Labels `693 → 181`)
![Official 294-Part Badge Before/After](docs/media/showcase_badge_294p.png)

### 2. Real STM32 + AMS1117 LDO Board (17 Parts · A4 · `~12 ms` · `direct-wire-local` Orthogonal `OSC_IN` Routing)
![STM32 + LDO Before/After](docs/media/showcase_stm32.png)

### 3. Real ESP32 USB-UART + Auto-Reset Board (16 Parts · A4 · `~12 ms` · `-49.7%` Area · Compact SOT-23 Ports)
![ESP32 P2 USB Before/After](docs/media/showcase_esp32_p2.png)

## Why SchLayout? / 为什么做 SchLayout？

Generic graph-layout engines (`elkjs`, `dagre`) do not understand electronic conventions (power up, GND down, core MCU + decoupling/crystal peripheral binding, title-block keepout, 5-grid snapping). SchLayout implements a deterministic two-phase EDA layout engine:

- **Phase A (Intra-Zone Convergence)**: Automatically clusters core chips with exclusive peripherals, enforces pin-side boundary semantics, snaps stubs to EasyEDA's 5-grid, and guards against layout regression ("never make it worse" gate).
- **Phase B (Inter-Zone Multi-Shelf Packing)**: Edge-affinity fallback chains + multi-shelf skyline packing with deterministic bounded backtracking and title-block keepout avoidance.
- **Verified Netlist Equivalence & Rollback**: Pre-write `getDocumentSource()` snapshot, post-write `getNetlistFile()` equivalence-class diff, and one-click rollback.

## Benchmarks (Real EasyEDA Pro Schematics) / 真实案例实测基准

| Scene | Sheet | Parts | Templates Passing | Zones | Area Reduction | Direct / Preserved Wires · Labels | Solve Latency | Verdict / Overlaps |
| --- | --- | ---: | --- | ---: | ---: | --- | ---: | --- |
| `messy_mcu_power.scene.json` | A4 | 6 | **4 / 4** | 1–2 | **+51.8% ~ +57.0%** | `2 direct · 13 lbl` (`direct-wire-local`) | **~8 ms** | **PASS · 0/0** |
| `ceshi_p1_real.scene.json` (STM32 + LDO) | A4 | 17 | **4 / 4** | 2 | **+19.7% ~ +22.3%** | `1 direct · 44 lbl` (`direct-wire-local`) | **~12 ms** | **PASS · 0/0** |
| `esp32_p2_usb_real.scene.json` (ESP32 USB-UART + Auto-Reset) | A4 | 16 | **4 / 4** | 2 | **+49.7% ~ +50.4%** | `0 · 50 lbl` | **~12–13 ms** | **PASS · 0/0** |
| `official_badge_294p.scene.json` (Official JLCEDA AI 4-Layer Badge) | A2 | 294 | **4 / 4** | 9 | **-1.6% ~ -1.8%** (4 compact blocks retained) | **48 rigid matrix buses · 181 lbl** (`-73.9%`) | **~240–295 ms** | **PASS · 0/0** |
| Legacy `.eprj2` pinless export (`15/16` parts without pins) | A4 | 16 | 0 / 4 (expected) | 3 | — | — | **~14–15 ms** | **Fail-closed (`applyReady=false`)** |

## Architecture / 一核三端架构

- **`pkg/layout` & `pkg/guard`**: Pure Go stdlib solver & geometric verifier (zero external deps). Directly importable by `easyeda-agent` and `edadesk`.
- **`cmd/schlayout`**: Standalone offline CLI (`schlayout plan --scene ... --diff-svg ...`).
- **`cmd/wasm` + `extension/`**: Same Go core compiled to WebAssembly (**1.3 MB** inside `.eext`), powering a zero-daemon EasyEDA Pro extension (Web & Desktop) with live capture, apply, netlist diff, and one-click rollback.
- **`web/`**: Static zero-backend Playground with semantic EDA symbols, cross-view net highlighting, view switching (`Before/After`, `After Only`, `Before Only`), zoom, and interactive zone pinning.

## Quick Start / 快速开始

```bash
# Test and build CLI, WASM, Web Playground, and EasyEDA .eext
make all

# Run standalone CLI
./dist/schlayout plan --scene testdata/ceshi_p1_real.scene.json --diff-svg dist/stm32-diff.svg

# Launch static Web Playground locally
python3 -m http.server 18955 --directory web
```

## EasyEDA Pro `.eext` Installation / 安装扩展

1. Run `make eext` to build `dist/schlayout_v0.5.0.eext` (~1.3 MB).
2. In EasyEDA Pro (Web or Desktop), open **Settings → Extensions → Extension Manager → Import Extension** and pick `dist/schlayout_v0.5.0.eext`.
3. Open a schematic page and click **SchLayout → 智能分区重排预览 (WASM)**.

## Ecosystem References & Inspiration / 开源参考

- [`tscircuit/schematic-match-adapt`](https://github.com/tscircuit/schematic-match-adapt) & [`tscircuit/schematic-autolayout`](https://github.com/tscircuit/schematic-autolayout) — Domain-specific schematic layout idioms & corpus benchmarking.
- [`Nic30/d3-hwschematic`](https://github.com/Nic30/d3-hwschematic) — Interactive cross-view net highlighting & zoom/pan inspection UX.
- [`nturley/netlistsvg`](https://github.com/nturley/netlistsvg) — Clean semantic power/ground/port SVG schematic styling.
- [`kieler/elkjs`](https://github.com/kieler/elkjs) & [`MrMint/elkjs-libavoid`](https://github.com/MrMint/elkjs-libavoid) — Obstacle-avoiding orthogonal channel routing reference for future intra-zone multi-chip routing.
- [`meawoppl/pastebom.com`](https://github.com/meawoppl/pastebom.com) — WASM-in-browser EDA vector viewer pattern.

## License

MIT — see [LICENSE](./LICENSE).
