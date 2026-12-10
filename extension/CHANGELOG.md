# Changelog

## v0.6.0 (2026-12-11)
- **原生 `.eprj3` 工程支持 (`pkg/eprj3`)**：纯 Go 离线解析 `.eprj3` 文件夹与 `.esch2` 行级记录（支持墓碑删除与多页枚举），无需启动 EDA 即可检查工程结构。
- **官方 `LCEDA-Pro` CLI 无头闭环 (`schlayout run --eprj3`)**：单命令打通官方 `LCEDA-Pro --headless` 采集 → 确定性求解 → 画布写回 → `getNetlistFile()` 网表等价校验 → 写回 `.eprj3` 磁盘或无损回滚 → 导出真实 PNG。
- **零依赖 MCP Server (`schlayout mcp`)**：内置标准 stdio JSON-RPC 2.0 MCP 服务，暴露 `schlayout_templates` / `schlayout_inspect_eprj3` / `schlayout_plan_scene` / `schlayout_run_eprj3` 供主流 AI Agent 直接调用。

## v0.5.0 (2026-12-09)
- **40× 求解性能加速**：新增 60 单位空间网格索引 `tidyAttachIndex`，294 器件官方 4 层板求解耗时从 10.9s 降至 **0.27s**。
- **大阵列内部总线刚体保线**：`auto_array_*`（如 16×8 LED 矩阵）整块平移时保留原有行列总线与线级网名，294 器件板标签数从 693 降至 **181（-73.9%）**。
- **EasyEDA Pro 线标支持**：自动分组全面支持 `wire.net` 线级网络标签与零散无源件合并。
- **SOT-23 分立管水平短桩 + FFDH 高度紧凑货架**：3–4 脚分立管高度缩减 82%，ESP32 USB-UART 跨线实板全部 4 套模板均通过并缩减约 **50%** 区面积。
- **无引脚旧版工程体检拦截**：缺失引脚几何的旧版导入场景快速 fail-closed 并输出明确诊断。

## v0.4.0 (2026-12-09)
- 新增 `schlayout.template/v1` 4 套工程规范布局模板与避障正交直连导线路由器。
- 扩展画布落盘支持直连导线创建、旋转取反自适应补偿与网络端口 `valueVisible` 显式可见修复。

## v0.1.0 – v0.3.0 (2026-12-09)
- 纯 Go 零依赖双阶段分区求解核心（`pkg/layout`、`pkg/guard`）、CLI、Go WASM、零守护进程 `.eext` 扩展与静态 Web Playground 首发。
