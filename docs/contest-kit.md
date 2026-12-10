# SchLayout 立项申报与参赛素材包（嘉立创EDA AI驱动硬件开发工具生态热身赛）

> 赛事官方主页：https://oshwhub.com/activities/ai-hardware-tool-ecosystem  
> 赛事时间：2026年12月3日 – 2027年2月12日（评审公示：2027年3月1日 – 3月8日）  
> 统一必填参赛话题：`#嘉立创EDA AI生态热身赛`

---

## 1. 「报名立项」表单直接复制稿（Stage 2 人工立项审核重点）

> 官方立项审核核心四项：**用户任务**、**CLI API 或 `.eprj3` 接入方式**、**核心目标**、**正常与异常场景的验收样例**。

- **参赛赛道**：**工具生态赛道**（`EDA 插件 · CLI / SDK / MCP`）
- **项目名称**：`SchLayout` — 基于嘉立创 EDA CLI / `.eprj3` 与 Go WASM 的确定性原理图智能分区重排引擎
- **GitHub 公开仓库**：https://github.com/zhoushoujianwork/schlayout （2026-12-09 赛期内新建，MIT 协议，持续提交）
- **在线零后端演示**：https://zhoushoujianwork.github.io/schlayout/
- **一句话简介**：  
  面向嘉立创 EDA 专业版与 AI 硬件 Agent 的确定性原理图重排求解器：直连官方 `LCEDA-Pro` CLI / `.eprj3` 并编译为 Go WASM `.eext` 扩展，支持 4 套工程排版模板、大阵列刚体总线保线、网表等价硬校验与一键回滚。

### 1.1 目标用户与痛点（用户任务）
- **目标用户**：使用 AI 生成/改版原理图的硬件开发者、需要批量整理跨线乱图的电子工程师、以及接入嘉立创 EDA CLI 构建硬件 Agent 的工具开发者。
- **核心痛点**：
  1. AI 生成或快速搭出的原理图普遍存在飞线横穿芯片、模块混杂、压住图签、标签重叠问题；
  2. 通用图布局库（ELK / Dagre）缺乏电子工程语义（不理解主控与专属退耦/晶振归属、电源上/地下、5 网格吸附、大阵列矩阵总线），且无法保证改图后网表 100% 等价；
  3. 传统外挂脚本依赖重型本地服务，难以同时兼容嘉立创专业版 Web/桌面端与无头 CLI 自动化流水线。

### 1.2 嘉立创 EDA CLI API 与 `.eprj3` 接入方式
1. **官方 CLI + `.eprj3` 无头闭环（核心新增能力）**：通过 `LCEDA-Pro open --path <project.eprj3> --headless` 与 `LCEDA-Pro eval` 直接调用官方 `eda.*` API（`dmt_Schematic.getAllSchematicPagesInfo`、`sch_PrimitiveComponent.getAll`、`sch_PrimitiveWire.getAll`、`sch_Document.getNetlistFile`、`sys_FileManager.getDocumentSource` / `setDocumentSource`），实现 `.eprj3` 工程的自动读取、确定性求解、画布写回、写后网表等价校验与异常自动回滚。
2. **零守护进程 `.eext` 扩展（Web & 桌面端通用）**：同一纯 Go 求解核编译为 WebAssembly（`schlayout_v0.5.0.eext`），在编辑器内一键读取当前页、切换 4 套工程模板实时预览、应用到画布并支持一键回滚。
3. **标准化 MCP / CLI 工具接口（面向 AI Agent 生态）**：提供 `schlayout plan`、`schlayout run --eprj3` 与 MCP Tool 接口，供 Claude Code / Codex / Google Antigravity / 嘉立创官方 Agent 在生成原理图后一键调用完成排版与几何验收。

### 1.3 核心立项目标（对应评审「目标验收表」，便于 AI 逐项核验 ≥ 80%）

| 编号 | 核心目标 | 量化验收标准 | 权重 | 当前状态 |
| --- | --- | --- | ---: | --- |
| G1 | 双阶段确定性分区求解器（纯 Go 零依赖） | 相同输入 100% 字节级确定；0 区框重叠、0 越界、0 压图签；支持 `netflag`/`netport`/`wire.net` 线标自动分组 | 20% | ✅ 已实现并通过单测 |
| G2 | 4 套工程习惯模板 + 避障正交直连导线 | `modular-decoupled` / `direct-wire-local` / `compact-mixed` / `single-function-page` 可声明切换；直连线不穿器件本体且不共线短路 | 15% | ✅ 已实现并视觉核验 |
| G3 | 百器件级性能与大阵列刚体总线保线 | 294 器件官方 4 层板求解 `< 500 ms`；16×8 LED 矩阵保留 48 条内部总线、标签缩减 `≥ 70%` | 15% | ✅ 已实现（~270 ms，-73.9%） |
| G4 | 嘉立创官方 `LCEDA-Pro` CLI + `.eprj3` 端到端闭环 | 单条命令对真实 `.eprj3` 工程完成 headless 采集 → 规划 → 落盘 → 网表等价核对 → 失败自动回滚，输出可核验报告与导出图 | 25% | 🚧 下一迭代实现（v0.6.0） |
| G5 | 零守护进程 Go WASM `.eext` 扩展 + 在线 Playground | 单个 `.eext` 包可在嘉立创专业版 Web/桌面端加载并实测落盘回滚；GitHub Pages 零后端 Playground 可直接交互复现 4 套实板 | 15% | ✅ 已实现并上线 |
| G6 | 异常/边界场景 Fail-Closed 安全护栏 | 无引脚旧版 `.eprj2`、排不下的高密页、网表不一致场景 100% 拒绝静默破坏画布并给出明确中文诊断或自动回滚 | 10% | ✅ 已实现并单测覆盖 |

### 1.4 正常与异常场景验收样例（至少 3 个可运行案例）

- **正常样例 1（中小实板 · 少标签直连）**：`testdata/ceshi_p1_real.scene.json`（真实 17 器件 STM32 + AMS1117 LDO，A4）  
  - 预期：`4/4` 模板全部 `pass` + `applyReady=true`，面积缩减 `19.7%–22.3%`，`direct-wire-local` 保留无交叉 `OSC_IN` 直连导线（标签 `47 → 44`），耗时 `< 20 ms`。
- **正常样例 2（跨线实板 · 紧凑混排与分立管规范化）**：`testdata/esp32_p2_usb_real.scene.json`（真实 16 器件 ESP32 USB-UART + `Q1`/`Q2` 自动下载，A4）  
  - 预期：`4/4` 模板全部 `pass` + `applyReady=true`，面积缩减 `49.7%–50.4%`，`Q1`/`Q2` 水平端口零重叠，耗时 `< 20 ms`。
- **正常样例 3（超大规模官方 4 层板 · 矩阵刚体保线与性能压测）**：`testdata/official_badge_294p.scene.json`（嘉立创官方 AI 4 层徽章，294 器件 / 717 引脚 / 188 线标，A2）  
  - 预期：`4/4` 模板全部 `pass` + `applyReady=true`，自动聚合为 9 个零重叠功能区，保留 48 条 16×8 LED 矩阵内部总线，全页标签 `693 → 181`（`-73.9%`），端到端耗时 `< 350 ms`。
- **正常样例 4（真实 `.eprj3` 官方 CLI 现场闭环 — v0.6.0 补齐）**：对真实 `.eprj3` 副本执行 `schlayout run --eprj3 ... --apply`  
  - 预期：自动完成 `LCEDA-Pro --headless` 采集 → 规划 → 落盘 → `getNetlistFile()` 等价类校验 `equivalent=true` → 导出前后对比图 → 可选一键回滚。
- **异常样例（Fail-Closed 护栏）**：缺失引脚几何的旧版 `.eprj2` 场景（`TestPinlessScenePreflightDiagnostic`）与固定分区撞图签场景  
  - 预期：`applyReady=false`，直接输出明确中文拒绝原因，对画布零改动。

---

## 2. 演示视频 90 秒分镜脚本（对齐官方 3 项硬要求）

> 官方视频三要素：**使用场景** · **真实操作与异常处理演示** · **对照立项目标的完成情况与局限说明**，发布标题/简介必带 `#嘉立创EDA AI生态热身赛`。

1. **0:00–0:15｜场景与痛点**：展示 AI 生成/实板原理图飞线横穿芯片（STM32 17 器件）与 294 器件官方徽章区框重叠的真实痛点。
2. **0:15–0:40｜真实输入与 4 套模板实操**：运行 CLI 跑通 3 套真实案例（`< 300 ms` 出图），并在 https://zhoushoujianwork.github.io/schlayout/ 切换 4 套模板、点击网络芯片跨视图高亮、Pin 固定区重算。
3. **0:40–1:05｜官方 CLI / `.eprj3` 与 `.eext` 现场闭环 + 异常拦截演示**：展示对真实 `.eprj3` 工程一键写回画布 + 网表等价校验 `equivalent=true` + 一键回滚；接着演示输入无引脚旧版场景或冲突固定区时引擎 fail-closed 拦截保护现场。
4. **1:05–1:30｜对照立项目标复盘与局限**：逐项对照 README 目标验收表说明达成度、当前已知局限（如暂不支持跨页自动拆页与短接符重排）及 3 行复现命令。
