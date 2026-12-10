<p align="center">
  <img src="docs/media/cover.png" alt="SchLayout — Chaotic Schematic to Clean Zoned Layout" width="100%" />
</p>

# SchLayout

`#嘉立创EDA AI生态热身赛`

**面向嘉立创 EDA 专业版的确定性原理图智能分区重排引擎（Pure Go + WASM + 官方 CLI / `.eprj3` + `.eext` 扩展）**  
**Deterministic Schematic Zoned Auto-Layout Engine (Go + WebAssembly + EasyEDA Pro CLI / `.eprj3` / `.eext`)**

- **参赛赛道 / Contest Track**：工具生态赛道（`EDA 插件 · CLI / SDK / MCP`）
- **在线零后端演示 / Live Playground (WASM)**：https://zhoushoujianwork.github.io/schlayout/
- **开源仓库 / Repository**：https://github.com/zhoushoujianwork/schlayout （MIT License）
- **立项与参赛素材包 / Contest Submission Kit**：[docs/contest-kit.md](docs/contest-kit.md)

SchLayout 将混乱、跨线或 AI 生成的原理图，通过纯 Go 确定性双阶段算法一键整理为符合硬件工程规范的模块化版面；支持 4 套工程布局模板、大阵列（如 256 颗 LED）内部总线刚体保线、写前快照与写后网表等价校验。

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

## Architecture / 一核四端架构

- **`pkg/layout`, `pkg/guard`, `pkg/eprj3`**: Pure Go stdlib solver, geometric verifier, and native `.eprj3` / `.esch2` reader (zero external deps).
- **`pkg/lcedacli` + `cmd/schlayout`**: Standalone CLI (`inspect`, `run --eprj3`, `plan`, `templates`) driving official `LCEDA-Pro --headless` CLI directly on `.eprj3` projects with `getNetlistFile()` equivalence verification and automatic rollback/save.
- **`pkg/mcp` (`schlayout mcp`)**: Zero-dependency stdio JSON-RPC 2.0 MCP Server exposing `schlayout_templates`, `schlayout_inspect_eprj3`, `schlayout_plan_scene`, and `schlayout_run_eprj3` to AI coding & EDA agents.
- **`cmd/wasm` + `extension/`**: Same Go core compiled to WebAssembly (**~1.6 MB** `.eext`), powering a zero-daemon EasyEDA Pro extension (Web & Desktop) + static zero-backend Web Playground (`web/`).

## 目标验收表 / Contest Acceptance Matrix (`#嘉立创EDA AI生态热身赛`)

| 编号 | 核心目标 | 验收标准 | 当前状态 | 复现验证方式 |
| --- | --- | --- | --- | --- |
| G1 | 双阶段确定性分区求解（纯 Go 零依赖） | 字节级确定；0 区框重叠 / 0 越界 / 0 压图签；支持 `wire.net` 线标自动分组 | ✅ 通过 | `go test -count=1 ./pkg/...` |
| G2 | 4 套工程习惯模板 + 避障正交直连导线 | 4 套模板差异化通过；直连导线不穿本体、不共线短路 | ✅ 通过 | `TestAllFourLayoutTemplatesDifferMeaningfully` |
| G3 | 百器件级性能与大阵列总线刚体保线 | 294 器件官方 4 层板 `< 500 ms`；保留 48 条 LED 矩阵总线、标签缩减 `≥ 70%` | ✅ 通过（~270 ms，-73.9%） | `TestRealOfficialBadge294Parts` |
| G4 | 嘉立创官方 `LCEDA-Pro` CLI + `.eprj3` 闭环 | 单命令对真实 `.eprj3` 完成 headless 读取 → 规划 → 落盘 → 网表核对 → 自动回滚/保存 | ✅ 通过（实测 `netlistEquivalent=true`） | `./dist/schlayout run --eprj3 testdata/ceshi-cli-probe --apply --rollback` |
| G5 | 零守护进程 Go WASM `.eext` + 在线 Playground | `.eext` 导入专业版可用；GitHub Pages 零后端 Playground 可复现 4 套实板 | ✅ 通过 | `make eext` / 打开在线 Playground |
| G6 | 异常场景 Fail-Closed 安全护栏 | 无引脚旧版场景/排不下场景拒绝破坏画布并给出明确中文诊断 | ✅ 通过 | `TestPinlessScenePreflightDiagnostic` |

## 快速安装与 4 个可运行测试案例复现 / Quick Start & Reproducible Test Cases

### 环境要求与安装
- Go `1.24+`（推荐 Go `1.26`）与 Python 3（仅用于打包 `.eext` 或本地静态预览）。

```bash
git clone https://github.com/zhoushoujianwork/schlayout.git
cd schlayout

# 1. 运行全部单元测试与真实板回归测试（含正常 + 异常案例）
go test -count=1 -v ./pkg/...

# 2. 一键构建 CLI、Go WASM、Web Playground 与 EasyEDA .eext 扩展
make all
```

### 可运行测试案例与预期输出（4 组真实/基准案例）

```bash
# 案例 1：17 器件真实 STM32 + AMS1117 LDO 板（少标签直连模板）
# 预期：verdict=pass, applyReady=true, 2 zones, 面积缩减 19.7%, 保留 1 条无交叉 OSC_IN 直连线 (labels 47→44), 耗时 ~12 ms
./dist/schlayout plan --scene testdata/ceshi_p1_real.scene.json --template direct-wire-local --diff-svg dist/case1_stm32.svg

# 案例 2：16 器件真实 ESP32 USB-UART + 自动下载电路（标准分区模板）
# 预期：verdict=pass, applyReady=true, 2 zones, 面积缩减 49.7%, Q1/Q2 水平端口零重叠, 耗时 ~12 ms
./dist/schlayout plan --scene testdata/esp32_p2_usb_real.scene.json --template modular-decoupled --diff-svg dist/case2_esp32_p2.svg

# 案例 3：294 器件嘉立创官方 AI 4 层徽章（A2 图框，188 线标 + 2×128 LED 矩阵）
# 预期：verdict=pass, applyReady=true, 9 zones (0 重叠), 保留 48 条刚体矩阵总线, 标签 693→181 (-73.9%), 耗时 ~240–295 ms
./dist/schlayout plan --scene testdata/official_badge_294p.scene.json --template modular-decoupled --diff-svg dist/case3_badge_294p.svg

# 案例 4：6 器件 MCU + LDO 乱图对比（紧凑混排模板，合并为单区）
# 预期：verdict=pass, applyReady=true, 1 zone, 面积缩减 51.8%, 保留 1 条直连线, 耗时 ~8 ms
./dist/schlayout plan --scene testdata/messy_mcu_power.scene.json --template compact-mixed --diff-svg dist/case4_compact.svg

# 案例 5：原生离线解析真实 .eprj3 文件夹工程（零 EDA 安装即可运行）
# 预期：project=ceshi-cli-probe format=folder pages=1 symbols=2 comps=2 wires=2 designators=[R1]
./dist/schlayout inspect --eprj3 testdata/ceshi-cli-probe

# 案例 6：官方 LCEDA-Pro CLI 无头操作真实 .eprj3 工程（采集 → 求解 → 落盘 → 网表等价核对 → 无损回滚）
# 预期：verdict=pass, apply.ok=true, netlistEquivalent=true, rollbackOk=true, rollbackNetlistEquivalent=true
./dist/schlayout run --eprj3 testdata/ceshi-cli-probe --template modular-decoupled --apply --rollback --diff-svg dist/case6_eprj3.svg

# 启动零依赖 stdio MCP Server（供 Claude Code / Codex / Antigravity / 嘉立创官方 Agent 接入）
./dist/schlayout mcp

# 启动本地 Web Playground 交互预览
python3 -m http.server 18955 --directory web
```

## EasyEDA Pro `.eext` Installation / 安装扩展

1. Run `make eext` to build `dist/schlayout_v0.6.0.eext` (~1.6 MB).
2. In EasyEDA Pro (Web or Desktop), open **Settings → Extensions → Extension Manager → Import Extension** and pick `dist/schlayout_v0.6.0.eext`.
3. Open a schematic page and click **SchLayout → 智能分区重排预览 (WASM)**.

## Ecosystem References & Inspiration / 开源参考

- [`tscircuit/schematic-match-adapt`](https://github.com/tscircuit/schematic-match-adapt) & [`tscircuit/schematic-autolayout`](https://github.com/tscircuit/schematic-autolayout) — Domain-specific schematic layout idioms & corpus benchmarking.
- [`Nic30/d3-hwschematic`](https://github.com/Nic30/d3-hwschematic) — Interactive cross-view net highlighting & zoom/pan inspection UX.
- [`nturley/netlistsvg`](https://github.com/nturley/netlistsvg) — Clean semantic power/ground/port SVG schematic styling.
- [`kieler/elkjs`](https://github.com/kieler/elkjs) & [`MrMint/elkjs-libavoid`](https://github.com/MrMint/elkjs-libavoid) — Obstacle-avoiding orthogonal channel routing reference for future intra-zone multi-chip routing.
- [`meawoppl/pastebom.com`](https://github.com/meawoppl/pastebom.com) — WASM-in-browser EDA vector viewer pattern.

## License

MIT — see [LICENSE](./LICENSE).
