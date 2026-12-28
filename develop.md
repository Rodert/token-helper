# token-helper 开发文档

面向贡献者与维护者的技术文档。产品介绍、下载与用户使用说明见 [README.md](README.md)（英文）。项目规则见 [AGENTS.md](AGENTS.md)，决策台账见 [visions.md](visions.md)。

## 架构

token-helper 是用 [Wails v2](https://wails.io) 构建的桌面应用（Go 后端 + React/TypeScript 前端）。核心逻辑与 UI 解耦，可用 mock 上游单测，不需要真实 API Key。

```
┌─────────────────────────────────────────────┐
│ frontend/  React + TypeScript 界面          │
│   左侧导航、状态条、节点/Key 面板、工具卡片网格、日志 │
├─────────────────────────────────────────────┤
│ app.go     Wails 绑定层（薄）               │
├─────────────────────────────────────────────┤
│ internal/core/  全部业务逻辑               │
│   工具探测与配置写入、备份/恢复、节点列表、  │
│   模型拉取、连通性测试、账号登录、          │
│   本地桥、deeplink、密钥存储、更新检查│
└─────────────────────────────────────────────┘
```

- `main.go` —— Wails 入口、单实例处理、deeplink 参数转发。
- `app.go` —— 把 core 函数暴露给前端，自身不含业务逻辑。
- `internal/core/` —— 全部可测逻辑：配置合并/写入、备份/恢复、HTTP 客户端、Grok 本地桥与客户端修补、密钥存储。

## 仓库结构

| 路径 | 内容 |
|---|---|
| `main.go`、`app.go` | Wails 入口与前端绑定 |
| `internal/core/` | 核心逻辑与单元测试（`core_test.go`、`phase2_test.go`） |
| `frontend/src/` | React 界面（`App.tsx`、`api.ts`、样式） |
| `nodes.json` | 预置节点列表，应用运行时拉取（见下文） |
| `docs/ci-workflow.md` | CI workflow 内容与维护规则 |
| `scripts/package.sh` | 三平台构建与安装包打包脚本（CI 调用） |
| `scripts/release.sh` | Release 发布脚本：校验和、上传、旧资产自动清理（CI 调用） |
| `build/appicon.png` | 应用图标（AppImage/安装包用） |
| `build/windows/installer/` | NSIS 安装包模板（注册 `token-helper://` 协议） |
| `docs/服务端对接.md` | 网页一键唤起 + 账号登录的服务端规格 |
| `docs/调试指南.md` | 真机验证打勾清单 |
| `AGENTS.md` | 项目规则（改动前必读） |
| `visions.md` | 决策台账与阶段计划 |

## 各工具配置写入方式

所有写入遵循同一契约：**合并写入，不整体替换**——只改托管字段，保留用户其他设置与注释；首次写入前把原文件快照到 `~/.token-helper/backups/<tool>/`（重复配置不覆盖原始快照）；原子写（临时文件 + rename），权限 `0600`；解析失败时原文件保持不动并报错。**恢复**把快照写回（包括删除原本不存在的文件）。

| 工具 | 配置文件 | 写入内容 |
|---|---|---|
| Claude Code | `~/.claude/settings.json` | `env.ANTHROPIC_BASE_URL`、`env.ANTHROPIC_AUTH_TOKEN`、`env.ANTHROPIC_MODEL` |
| Claude 桌面端 | `Claude-3p/configLibrary/<uuid>.json` + `_meta.json` + 主/3P `claude_desktop_config.json`（deploymentMode） | 一键直写 3P profile 生效（参考 cc-switch 公开行为）：gateway 平键（inferenceProvider/BaseUrl/ApiKey/AuthScheme/inferenceModels），claude-* 角色模型直连节点、非角色经本地桥 /v1/messages 映射；合并保留 mcpServers/preferences，多文件备份逐字恢复；只提示重启客户端，零手动步骤。 |
| ChatGPT / Codex | `~/.codex/config.toml` | `model_provider` + `[model_providers.token-helper]`（`base_url` 带 `/v1`、`wire_api = "responses"`、`experimental_bearer_token`）。定向文本编辑，保留注释与其他段落；刻意不用 TOML 序列化库。 |
| DeepSeek Harness | `$DSH_HOME/profiles/web/cordis.patch.yml`（默认 `~/.dsh`）+ `~/.dsh/.credentials.yaml` | `llm-pi-ai.providers.token-helper`（displayName/apiKeyEnv/api=openai-completions/baseURL 带 `/v1`/models）+ `agent-default-model`；密钥进 `.credentials.yaml` 的 `refs.TOKEN_HELPER_API_KEY`。YAML 定向文本编辑保留已有 provider/段/注释；两个文件都备份、恢复回原样。 |
| WorkBuddy | `~/.workbuddy/models.json`（兼容旧路径 `~/.workbuddy-ai`） | 托管条目（`token-helper:<model>`）置顶，保留手动添加的模型；数组与对象两种文件形态都处理。 |
| Gemini CLI | `~/.gemini/.env` | `GEMINI_API_KEY`、`GOOGLE_GEMINI_BASE_URL`。定向行编辑，保留其他行。 |
| OpenCode | `~/.config/opencode/opencode.json` | `provider.token-helper`（`@ai-sdk/openai-compatible`） |
| Grok Build（原 Cursor） | `~/.grok/config.toml`（终端版）+ 桌面修补（见下节）+ `~/.token-helper/cursor_config.json`（三件套摘要） | 一张卡一键配置：终端版自定义模型保底 + 本地桥默认开启并修补桌面版（免费/未登录可用），三件套降为辅助小字。 |

## Grok Build 本地桥与客户端修补（2026-12-27 正式集成）

- **默认开启**：应用启动（已有节点+Key）与一键配置 Grok Build 时自动启动；卡片开关可手动关，关闭时逐字还原客户端指向官方并停桥。免费套餐/未登录同样可用（本地账号应答不依赖 Grok 登录）。无实验文案，卡片与其他工具一致。
- **桥**（`internal/core/bridge.go` + `grokbridge.go`）：127.0.0.1 **固定端口 18969**（联调原型 8969 不采用；被占明确报错不避让，因客户端指向固定地址）。Connect-RPC/h2c 模拟后端：`DashboardService/GetMe` 给可用账号状态、`AvailableModels` 注入用户模型、`agent.v1.AgentService/Run` 双向流翻译到用户节点 OpenAI 兼容上游（流式文本/推理/工具调用）；未知 Connect 端点脱敏记录到 `~/.token-helper/logs/grok-bridge.jsonl`（不记 Key/令牌明文）并回空流；**桥日志启动即创建**（含 `bridge-start` 事件），零请求也可查：文件不存在=桥未启动，有启动事件但无请求=客户端本地拦截。Run 强制实例令牌（注入客户端的本地令牌签名段）；OpenAI 代理端点 `/v1/*` 保留兼容。
- **导向多策略**（`grokbundle.go` + `grokstate.go`，按 `product.json` 版本探测）：① 修补 `resources/app/out/vs/workbench/workbench.{desktop,glass}.main.js` 内后端地址为本地桥并同步 `product.json` 校验和（SHA-256 base64 去填充）；② `state.vscdb` 目标键组合（`storedServerBackendUrl`、本地 access/refresh 令牌 `iss=cursor-client`、会员类型/状态/邮箱键）只快照目标键、事务写入、绝不整库拷贝（库可达数 GB）；③ 用户 `settings.json` 设 `cursor.general.disableHttp2=true`、`http.proxySupport=on`；④ 3.34+ 写私有推理 TOML（`~/.token-helper/grok-build-private-inference.toml`，responses 后端指向桥 `/v1`）；⑤ ≤3.33 启动客户端带 `--test-backend-url` + `MOLTEN_GLASS_BACKEND_URL`。客户端运行中自动退出→修补/还原→自动重开（修补后直接启动二进制带 `CURSOR_PRIVATE_INFERENCE_CONFIG` 等 env，`open -a` 不传 env 已弃用）；任一步失败回滚；「恢复原样」逐字还原全部（含无快照时移除可识别注入，解除本地拦截）。**严格判定（2026-12-28）**：双 workbench 都必须处理、官方地址形态变体（scheme/转义斜杠/默认端口/裸 host/正则转义）全扫描、残留官方形态报错回滚、`product.json` 校验和必须同步（缺键报错）、写后复读校验；状态「已修补」须双文件无残留+校验和一致+state 同指本地+settings（JSONC 注释/尾逗号容忍、损坏明确报错）/私有推理 TOML（写失败报错回滚）全成立，否则 `issues` 逐项列明未生效；新旧名统一同一安装对象（Grok Build 优先、应用目录与状态库同名配对）；客户端更新覆盖修补后应用启动自愈重跑（曾修补、桥开启、客户端未运行）。**参考对照补齐（2026-12-28）**：bundle 域名全集（api/api2-5/agent*.cursor.sh/api.cursor.com/origin/repo42）+livePreviewUrl 不算接管；state 路由键 `applicationUser` cursorCreds 全字段（backendUrl/origin/repo/telem/cmdk/geoCpp/cppConfig/bcProxy/cpp/agentPrivacy/agentNonPrivacy）+`cursorai/serverConfig` 同步本地、快照合并新键逐字还原；本地账号 ultra+`cachedSignUpType=Google`；桥端点面 GetUsableModels（namedModelSectionIndex=38）/GetDefaultModel(+ForCli/Nudge)/GetServerConfig/IsConnected/HealthCheck/ServerTime/账号用量 unary（connect+proto 流帧、application/proto 裸 protobuf、JSON 三形态）/BidiAppend+RunSSE 会话配对/AgentServerMessage 帧（textDelta:1/thinkingDelta:4/heartbeat:13/turnEnded:14）；3.34+ 私有推理门控（engine forced/选择器解锁、daemon 团队启用+AdmitRun 本地准入、workbench readStored，独立备份、形态未识别报错；AnyCursor engine 模型目录注入未采用，模型走桥端点+TOML）。
- **sqlite 驱动**：`modernc.org/sqlite` 纯 Go 无 CGO，三平台交叉编译不改 CI；实测 stripped 二进制增量约 +4.4MB（darwin/arm64 1.1MB→5.5MB，windows/amd64、darwin/amd64 均可交叉编译）。不用系统 sqlite3（Windows 无自带）。
- **证据等级**：只改 `storedServerBackendUrl` 被本地拦截（「已切换到其他服务器」、零请求）为 3.36.4 真机实测；bundle JS+校验和+state+settings 组合来自 AI-Helper 公开教程行为描述（v1.0.97，2026-12-23），启动参数失效版本线来自公开 issue/README（3.32 renderer 收不到、3.34+ 忽略，来源间有出入），私有推理 AdmitRun 权益校验为 3.35+ 公开报告。**本实现尚未真机验证绕过拦截**：协议字段号为尽力猜测，靠脱敏日志迭代跟版；界面如实提示拦截时恢复原样，不宣称可用。跟版维护：客户端更新覆盖 bundle 修补后应用启动自愈重跑（或重新一键配置）；条款风险界面小字明示。借鉴项目 TF49/AI-Helper（MIT, Copyright (c) 2025 Jason Young）、HuZhenhan/Cursor-Byok-Community（MIT, Copyright (c) 2026 leookun）、EngramLabs-si/AnyCursor（MIT, Copyright (c) 2026 AnyCursor contributors）、ApexGP/cursor-byok（MIT, Copyright (c) 2026 ApexGP）已克隆本地逐文件对照（2026-12-28），借鉴处代码注释保留版权声明。

## Key 处理与安全规则

- Key、账号会话与本地桥令牌优先存**系统钥匙串**（`zalando/go-keyring`：macOS Keychain / Windows 凭据管理器 / Linux Secret Service）。钥匙串不可用时回退 `~/.token-helper/secrets.json`（`0600`）并在界面提示。`~/.token-helper/settings.json` 永不含明文 Key；旧版明文 Key 自动迁移进钥匙串并清除。
- Key 永不出现在日志、错误信息与探测结果中；上游错误回显 Key 时，展示前必须抹除。
- 节点测速**不带 Key**。连通性测试按工具协议发一条最小流式请求（Anthropic Messages / OpenAI Responses / Chat Completions）并返回首包耗时——消耗极少量真实额度。
- 账号登录或网页唤起拿到的 Key 只发往该平台自有域名。填写自定义第三方端点时，界面明确提示 Key 将发往的域名。
- deeplink 永不接受明文 Key：`token-helper://configure` 链接携带 `key`/`token`/`secret`/`password` 参数直接拒绝（见下文服务端对接）。

## 预置节点与远程节点列表

接入点固定 `https://ai.silicogrove.com`（2026-12-28 用户定版），接入页不展示节点选择；授权登录后每张工具卡选平台分组，自动创建/复用该工具专属令牌（`token-helper-<工具>`）作为专属 Key。手动配置在设置「配置中心」：第三方接入地址（改了才覆盖固定接入点）、通用 API Key、每工具专属 Key。远程 [`nodes.json`](nodes.json) 下发默认关闭，显式配置才开启。

## 本地开发

环境要求：

| 工具 | 版本 |
|---|---|
| Go | 1.26+（与 `go.mod` 对齐） |
| Node | 24 |
| Wails CLI | v2.17.4（与 `go.mod` 对齐）：`go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4` |
| Windows | WebView2 Runtime（Windows 11 内置）；本地构建需 gcc (mingw)，或走 CI |
| macOS | Xcode Command Line Tools |
| Linux | `libgtk-3-dev`、`libwebkit2gtk-4.1-dev`、`build-essential`、`pkg-config` |

```bash
git clone https://github.com/Rodert/token-helper.git
cd token-helper

# 核心测试与 vet（全部 mock 上游，不发真实请求）
go test ./...
go vet ./...

# Linux 上根包链接 GTK/WebKit，需加 build tag：
go test -tags webkit2_41 ./...
go vet -tags webkit2_41 ./...

# 前端（类型检查 + 构建）
cd frontend && npm install && npm run build && cd ..

# 桌面应用：开发模式（热重载）/ 本地打包（产物在 build/bin/）
wails dev
wails build
wails build -platform windows/amd64
wails build -platform darwin/universal   # Intel + Apple 芯片通用包
wails build -platform linux/amd64 -tags webkit2_41

# 三平台安装包（与 CI 相同入口，产物在 dist/）
bash scripts/package.sh windows/amd64    # NSIS 安装程序（需 makensis）
bash scripts/package.sh darwin/universal # DMG
bash scripts/package.sh linux/amd64      # AppImage
```

## 测试要求

- 推送前 `go test ./...`、`go vet ./...` 与前端构建（`npm run build`，含 `tsc`）必须全过。
- 配置合并/备份恢复、各工具格式、模型拉取与连通性测试必须有 **mock 上游**单元测试。开发与自动化测试禁止用真实 Key 发付费请求。
- 已覆盖边界：配置损坏（JSON/TOML）、只读文件、无备份恢复、节点地址规范化、deeplink 携带明文 Key、本地桥未授权请求、Grok 修补/还原逐字、帧编解码、Run 翻译 mock、默认开/手动关状态机、Key 不泄露、钥匙串回退、远程节点校验与回退、版本比较。
- Windows/macOS 打包与真实客户端效果只能在对应系统验证（清单见 `docs/调试指南.md`）。没在真机跑过，不许声称该平台打包可用。

## CI 与发布

`.github/workflows/build.yml` 在每次 push `main`（只改 `**.md`/`docs/**`/`nodes.json`/`LICENSE` 的文档类 push 不触发，tag 不受 paths-ignore 影响）、push `v*` tag、以及手动 workflow_dispatch 时运行。test 与 build 并行，release 同时等两者，单测失败仍不发布：

1. **test** —— 前端构建（tsc+vite）+ `go vet`/`go test ./internal/...`；不装 GTK/WebKit（根包由 build 矩阵编译）。
2. **build** —— 矩阵：Windows amd64（`windows-latest`）、macOS universal（`macos-latest`，`darwin/universal`）、Linux amd64（`ubuntu-latest` + GTK/WebKit 依赖）。产物为安装包：`token-helper-windows-amd64-installer.exe`（NSIS，注册 `token-helper://` 协议）、`token-helper-macos-universal.dmg`（.app + Applications 快捷方式）、`token-helper-linux-amd64.AppImage`。打包逻辑全部在 `scripts/package.sh`（构建、签名占位、安装包制作），workflow 只调用脚本，改打包不用改 workflow。
3. **release** —— 发布逻辑全部在 `scripts/release.sh`（生成 `SHA256SUMS.txt`、`gh` CLI + `GITHUB_TOKEN` 发布，`permissions: contents: write`），workflow 只调用脚本，改发布不用改 workflow：
   - push `main` → 更新滚动的 **`dev` 预发布**（产物覆盖，说明里写提交号；`dev` tag 本身停在首次创建处）；
   - push `v*` tag → 创建/更新该 tag 的正式 Release；
   - 上传后自动清理旧资产：删除 Release 中不在当前产物清单（三个安装包 + `SHA256SUMS.txt`）内的 `token-helper-*` 旧资产（如旧 zip/tar.gz）；非 `token-helper-` 前缀的手动上传文件不动，清理失败只警告不阻塞发布。

Go 版本取自 `go.mod`（`go-version-file`，开模块/构建缓存），Node 24（npm 缓存），Wails CLI 与 `go.mod` 版本锁定且二进制走 actions/cache（key 含版本+OS+架构），appimagetool 同样缓存；Linux apt 只跑一次（`--no-install-recommends`、免 update、失败回退）；Windows 先查 runner 预装 NSIS 路径、找不到才 choco；wails build 带 `-m -nosyncgomod -skipbindings -trimpath -ldflags "-s -w"`，前端 `npm ci`；artifact 上传不压缩（`compression-level: 0`）；release 稀疏检出。同一 ref 的并发运行会取消旧的，只打包最新一次推送。

**workflow 维护规则：** 维护者的自动化通道没有 `workflows` 权限，`.github/workflows/build.yml` 需手动维护。定版内容在 [`docs/ci-workflow.md`](docs/ci-workflow.md)，必须与仓库内文件逐字一致；改 CI 时先改文档，再由维护者手动提交 workflow 文件。自动化推送批次永不包含 `.github/workflows/`，也不得删除或覆盖它。

## 代码签名（计划中，占位已就绪）

当前产物未签名，首次打开的系统警告与用户放行步骤见 README。workflow 里已有签名步骤，配好 secrets 自动启用——在此之前自动跳过，未签名产物照常发布。

- **macOS**（已有付费 Apple Developer Program 会员）：secrets 为 `MACOS_CERT_P12_BASE64`、`MACOS_CERT_PASSWORD`、`MACOS_SIGN_IDENTITY`、`APPLE_API_KEY_BASE64`、`APPLE_API_KEY_ID`、`APPLE_API_ISSUER_ID`。`scripts/package.sh` 把 Developer ID 证书导入临时钥匙串，hardened runtime 签名，`notarytool` 公证，`stapler` 装订票据。配置步骤见 `docs/调试指南.md` 第 6 节。
- **Windows**（证书未购买；倾向 Certum 3 年期云签名 OV）：secrets 为 `WINDOWS_CERT_PFX_BASE64`、`WINDOWS_CERT_PASSWORD`。`scripts/package.sh` 用 `signtool` 签 NSIS 安装包 exe（SHA-256 + 时间戳）；若云签名服务需专用工具，替换该条命令即可，secrets 命名沿用。

## 服务端对接

两个功能与平台服务端交互，完整规格见 [`docs/服务端对接.md`](docs/服务端对接.md)。

**浏览器授权登录（主流程，2026-12-27 定版）。** 点账号区「浏览器授权登录」→ 应用生成随机 state 打开默认平台 `https://ai.silicogrove.com/token-helper/authorize?state=...&app=token-helper&redirect_uri=token-helper://auth`（平台地址/授权路径可配置）→ 网页借 New API 登录态确认（验证码/2FA 在网页完成）→ 跳 `token-helper://auth?code=<一次性短码>&state=...` → 应用校验 state（不匹配/超时/重放拒绝）后 `POST /api/token-helper/exchange` 兑换会话+Key，余额/累计/分组/自动填 Key 拉模型全通。服务端交付物 `server/token-helper-auth/`：独立小服务不改 New API 源码，同域名反代 `/token-helper/*`+`/api/token-helper/*`，短码 5 分钟一次性只存哈希、限流；部署 3 步见其 README，未真机部署验证。

**网页一键唤起（兼容）。** 网页控制台打开 `token-helper://configure?code=<一次性短码>&node=<端点>`，同一兑换接口预填界面。链接携带明文 Key 直接拒绝。`token-helper://` 协议注册由 Windows NSIS 安装包自动完成（HKCU，卸载清除），macOS Info.plist 声明；调试期手动注册方法见 `docs/调试指南.md` 第 5 节。

**账号登录（New API 风格接口）。** 客户端直接用平台现有接口，服务端无需改造：

| 接口 | 用途 |
|---|---|
| `POST /api/user/login` | 用户名/密码登录（后端接口保留，账号页无此入口） |
| `GET /api/user/self` | 用户信息 / 余额（`quota`、`used_quota`） |
| `GET /api/status` | `quota_per_unit` + `quota_display_type`/币种，余额与累计已用换算（人民币平台显示 ¥） |
| `GET /api/user/self/groups` | 当前用户可用分组（倍率/描述） |
| `PUT /api/token/` | 更新令牌切换分组（先读详情保留原有限制字段） |
| `GET /api/token/?p=0&size=100` | 令牌列表（Key 可能脱敏） |
| `POST /api/token/:id/key` | 取令牌明文 Key |
| `POST /api/token/` | 创建令牌 |

登录成功后自动填入令牌 Key、拉取模型并直达工具一键配置；令牌行可切换分组（Codex 等多分组场景），切换后刷新模型列表并提示重新一键配置受影响工具。账号页只留浏览器授权登录主按钮+平台地址（默认 https://ai.silicogrove.com），不设用户名/密码输入与密码登录入口——浏览器已有登录态直接确认，未登录时授权页引导先在网页登录（验证码/两步验证在网页完成，永不尝试绕过）；后端密码登录接口保留不用。会话存钥匙串。

**更新检查。** 应用查 GitHub Releases 比较版本，提示并打开下载页，不做静默自更新。

## 贡献规范

- 先读 [AGENTS.md](AGENTS.md)——项目硬规则在那里（配置写入契约、Key 安全、许可红线）。
- 改动前先同步远端，推送前复查远端 HEAD；禁止强推，禁止基于过期基线推送。
- 一个阶段一批次推送，不逐文件推。commit message 与对外文案（README/Release/产物说明）用英文；内部文档（develop.md/visions.md/AGENTS.md）中文。
- 讨论确认的决策同批次写进 `AGENTS.md` 与 `visions.md` 台账；被推翻的旧说法删除，不留矛盾。
- 本项目采用 MIT License（2026-12-28 放开）。参考项目（TF49/AI-Helper、farion1231/cc-switch）同为 MIT，许可兼容；借鉴机制时保留必要的版权/许可声明。
- README 是对外产品页（英文），技术细节放本文件（中文）。行为变更时两处同步。
