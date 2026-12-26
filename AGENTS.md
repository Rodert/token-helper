# token-helper 项目规则

本地桌面助手：让 API 用户一键把 API 地址 / Key / 模型配置进 Claude Code、Codex / ChatGPT 桌面端、WorkBuddy、Gemini CLI、OpenCode 等工具，不用手改配置文件。Cursor 本地 Bridge 为第二期。

## 仓库纪律

- 每次改动前先同步远端基线（`git pull --rebase` 或核对远端 HEAD），推送前再复查远端 HEAD，禁止基于过期基线推送、禁止强推。
- 一个阶段一批次推送，不逐文件推；commit message 用简体中文。
- 讨论确认的核心点当轮写进本文件与 `visions.md` 台账并随批次推送，没写进等于没定版；改版同步删旧说法，不留矛盾。
- CI workflow 文件（`.github/workflows/*`）当前推送通道无 workflows 权限：内容维护在 `docs/ci-workflow.md`，由维护者手动添加到仓库，不要混进推送批次。

## 许可红线

- 本项目采用 PolyForm Noncommercial License 1.0.0（见 `LICENSE` 与 README License 段，原文勿改）。
- 参考项目 TF49/AI-Helper、farion1231/cc-switch 均为 MIT：**只参考配置格式与行为，禁止复制其代码**，避免与本项目非商用许可冲突。

## 已定决策（2026-12-26）

- 技术栈：Wails v2（Go）+ React/TypeScript；目标平台 Windows + macOS；界面简体中文。
- 默认接自有 API，预置节点 `https://ai.chongplus.plus`（推荐）、`https://api.chongplus.plus`（备用）；节点列表支持远程下发（地址可配置，拉取失败回退内置列表），未配置远程地址时只用内置列表。
- 预留任意第三方 API：自定义 Base URL + Key，界面必须明确提示 Key 将发往该第三方域名。
- 第一版粘贴 Key；网页一键唤起（deeplink 一次性短码）、账号登录自动拿 Key、余额查看放第二期。
- Cursor 第一版仅探测 + 引导，不修补客户端；本地 Bridge 第二期。

## 配置写入规则

- 合并写入：只改托管字段，保留用户其他设置、注释与手动添加的模型。
- 写前备份：首次修改前把原始配置快照到 `~/.token-helper/backups/<tool>/`，一键恢复回到接手前状态；重复配置不覆盖原始快照。
- 原子写：临时文件 + rename；解析失败时原文件保持不动并报错。
- TOML（Codex `config.toml`）与 `.env`（Gemini）用定向文本编辑保留注释与顺序，不引入会重排/丢注释的序列化库。

## Key 安全规则

- Key 只存本机：应用设置 `~/.token-helper/settings.json` 权限 0600；写入各工具配置文件的权限 0600。
- 日志、错误信息、探测结果永不回传/打印明文 Key；上游错误回显中的 Key 必须抹除。
- 节点测速不带 Key；连通性测试是真实最小流式请求（消耗极少量额度），开发与自动化测试一律用本地 mock，禁止用真实 Key 发付费请求。
- 系统钥匙串（macOS Keychain / Windows DPAPI）集成预留 `SecretStore` 接口，第二期接入。

## 验证要求

- `go test ./...`、`go vet ./...`、前端 `npm run build`（含 tsc）全过才可推送。
- 配置合并/备份恢复/各工具格式/模型与测试接口必须有单元测试覆盖（mock 上游）。
- 未在真实 Windows/macOS 上验证的打包与安装行为，报告时明说未验证，不许声称已打包成功。
