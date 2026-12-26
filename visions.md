# visions — 决策台账与阶段计划

## 产品定位

给自有 API 用户的本地桌面助手：下载打开 → 选节点 → 粘贴 Key → 选模型 → 点一下，自动把 Claude Code、Codex / ChatGPT 桌面端、WorkBuddy、Gemini CLI、OpenCode 配置好并可测试连通，不用手改配置文件。不是通用供应商管理器（那是 cc-switch 的定位），核心是「我的用户不会接我的 API」。

参考项目（均 MIT，只参考配置格式/行为，不复制代码）：

- TF49/AI-Helper：Bob API 自有的一键配置工具，与本项目需求最接近（登录自动拿 Key、Cursor 本地 Bridge、余额用量）。
- farion1231/cc-switch：通用全能供应商管理器，只参考各工具配置文件格式。

## 决策台账

| 日期 | 决策 | 说明 |
|---|---|---|
| 2026-12-26 | 许可证 PolyForm Noncommercial 1.0.0 | README 双语 License 段 + LICENSE 全文；商用需单独书面授权 |
| 2026-12-26 | 默认自有 API + 预留第三方 | 预置 `ai.chongplus.plus`（推荐）、`api.chongplus.plus`（备用）；可填任意第三方 Base URL + Key，界面提示 Key 发往域名 |
| 2026-12-26 | 节点远程下发预留 | 远程 URL 可配置（设置/环境变量），拉取失败回退内置列表；暂无线上端点，默认不生效 |
| 2026-12-26 | 第一版粘贴 Key | 网页一键唤起、账号登录自动拿 Key 放第二期 |
| 2026-12-26 | Cursor 第二期 Bridge | 第一版仅探测 + 引导，不修补客户端 |
| 2026-12-26 | Wails v2（Go）+ React/TS | 与 wxbot 同栈；Windows + macOS；简体中文界面 |
| 2026-12-26 | TOML/.env 定向文本编辑 | 保留注释与顺序，不引入丢注释的序列化库 |
| 2026-12-26 | Key 本地 0600 文件 | 预留 SecretStore 接口，钥匙串第二期 |

## 第一期（MVP，本次交付）

- 工具探测 + 一键配置（合并写入、写前备份 `~/.token-helper/backups`、原子写、一键恢复）：
  Claude Code、Codex / ChatGPT 桌面端、WorkBuddy（兼容 `~/.workbuddy-ai`）、Gemini CLI、OpenCode；Cursor 仅探测 + 引导。
- 节点选择（2 预置 + 自定义）、测速（不带 Key）、模型列表拉取、按协议最小流式连通性测试（Anthropic Messages / OpenAI Responses / Chat Completions）。
- 前端：工具卡片矩阵、配置面板、操作日志。
- CI workflow 内容见 `docs/ci-workflow.md`，需维护者手动添加（推送通道无 workflows 权限）。

## 第二期（待排期）

- Cursor 本地 Bridge（协议转换 + 可还原客户端修补，托盘常驻）。
- 网页一键唤起：控制台点「一键配置」→ deeplink 一次性短码换 Key（不把 Key 明文放链接）。
- 账号登录自动拿 Key、余额/用量查看。
- 系统钥匙串存 Key（Keychain / DPAPI）。
- 节点远程下发正式端点上线后启用默认远程 URL。
- 安装包签名/公证与自动更新。

## 验证记录

| 日期 | 内容 | 结果 |
|---|---|---|
| 2026-12-26 | `go test ./...`（配置合并/备份恢复/各工具格式/mock 模型与测试接口/节点回退/权限） | 见推送报告 |
| 2026-12-26 | `go vet ./...`、前端 tsc + vite build | 见推送报告 |
| — | Windows/macOS 真机打包与安装 | 未验证（Linux VM 环境），待 CI/真机 |
