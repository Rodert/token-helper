# token-helper 项目规则

本地桌面助手：让 API 用户一键把 API 地址 / Key / 模型配置进 Claude Code、Claude 桌面端、ChatGPT / Codex、WorkBuddy、DeepSeek Harness、Gemini CLI、OpenCode、Grok Build（原 Cursor）等工具，不用手改配置文件。

## 仓库纪律

- 每次改动前先同步远端基线（`git pull --rebase` 或核对远端 HEAD），推送前再复查远端 HEAD，禁止基于过期基线推送、禁止强推。
- 一个批次的任务全部改完再 push，尤其是小任务不要改 10 个文件推 10 次；逐文件推送会反复触发 CI 并取消上一轮打包（2026-12-27 用户定版）。
- 一个阶段一批次推送；commit message 用英文（2026-12-27 定版，可掺繁体中文但以英文为主）。
- **版本号规则（2026-12-27 用户定版）**：每次打包版本必须可区分，用户分不清哪个是哪个不许交付。正式版用 `v*` tag 版本（如 v0.3.1）；dev 打包自动带递增小版本号并详细露出（2026-12-27 用户定版「每次打包都要写详细的版本号而且都要露出来，方便定位问题」）：`v<基础小版本>-dev.<CI run number>+<commit短号>`（如 v0.3.1-dev.42+abc1234），tag 正式版 `v<tag>+<commit短号>`，由 `scripts/package.sh` 注入 `core.Version/BuildCommit/BuildTime`；界面顶部状态条首位醒目完整显示不截断不被盖住（2026-12-28 用户定版：「把版本号放到一个明显的位置上，不要每次都盖住」；侧栏品牌区不再放版本徽标），设置/使用日志页显示构建信息（版本/commit/构建时间），`--version` 一致，本地打包用日期时分后缀。每批次功能推送后基础小版本已含在 dev 序号里，正式版发布后把 `core.BaseVersion` 升到再下一个小版本；交付/报告时必须写明本次版本号。
- **每批次临时开发包（2026-12-27 用户定版）**：「你每一个批次改完，都生成一个临时的开发包，然后我在本地要进行测试。」每批次推送后必须确认 dev 临时开发包 CI 构建完成，报告版本号 + 三平台下载直链（Windows exe/macOS DMG/Linux AppImage）供用户本地测试；CI 未完成/失败如实报告并跟进，不得只报 commit 就算交付。
- 每次 push 后，助手要问用户一次是否要打 tag（打 `v*` tag 自动构建正式版 Release）；tag 本身由用户手动打（自动化通道无建 tag 权限），助手只负责提醒询问（2026-12-27 用户定版）。
- 对外文案英文：README、Release 标题与说明、产物说明、commit message；内部文档 develop.md/visions.md/AGENTS.md 中文保留。
- 每次推送批次必须在 `visions.md`「变更记录」追加一条（日期、commit 短号、改了什么，日期倒序）。
- 讨论确认的核心点当轮写进本文件与 `visions.md` 台账并随批次推送，没写进等于没定版；改版同步删旧说法，不留矛盾。
- CI workflow 文件（`.github/workflows/*`）当前推送通道无 workflows 权限：已由维护者手动添加并更新 `.github/workflows/build.yml`（初版 89aff31，安装包版 26b3766），内容与 `docs/ci-workflow.md` 逐字一致；后续改 CI 两处同步，workflow 文件仍由维护者手动提交，不要混进推送批次，批次也不得删除/覆盖它。打包逻辑在 `scripts/package.sh`、发布逻辑（校验和/发布/旧资产白名单自动清理）在 `scripts/release.sh`，改打包或发布只推脚本即可；Release 中不在当前产物清单内的 `token-helper-*` 旧资产自动删除，非该前缀的手动文件不动。

## 许可红线

- 本项目采用 MIT License（2026-12-28 用户定版放开：开源兼容性改到最开放、后续给大家用；见 `LICENSE` 与 README License 段）。原 PolyForm Noncommercial 非商业限制已删除，不再保留商用须单独授权的说法。
- 参考项目 TF49/AI-Helper、farion1231/cc-switch 均为 MIT，与本项目许可兼容；借鉴其机制时保留必要的版权/许可声明。
- Grok 桥拦截借鉴项目 HuZhenhan/Cursor-Byok-Community、EngramLabs-si/AnyCursor、ApexGP/cursor-byok 亦均为 MIT（2026-12-28 查 LICENSE 核实），与本项目 MIT 兼容；仍只借鉴机制/行为自实现、不复制代码。

## 已定决策（2026-12-26）

- 技术栈：Wails v2（Go）+ React/TypeScript；目标平台 Windows + macOS（universal，Intel+Apple 芯片）+ Linux；界面简体中文。
- **接入点固定（2026-12-28 用户定版）**：接入地址直接固定 `https://ai.silicogrove.com`，**接入页不展示节点选择**（无高速/主节点、无测速选节点）；旧版存的 chongplus 节点地址自动失效。想用第三方在设置「配置中心」手动改接入地址，改了才覆盖固定接入点，界面提示 Key 发往域名。远程 nodes.json 下发默认关闭（免旧列表改回接入点），显式配置才开启。
- 预留任意第三方 API：自定义 Base URL + Key，界面必须明确提示 Key 将发往该第三方域名。
- Key 获取（2026-12-27 用户定版浏览器授权为主）：**浏览器授权登录**——点登录打开默认平台 `https://ai.silicogrove.com` 授权页（平台地址/授权路径 `/token-helper/authorize` 均可配置覆盖），带随机 state+应用标识，网页登录确认后跳回应用兑换会话/Key/余额/分组：**回跳主通道为本地回环回调**（2026-12-28 真机：macOS 未签名应用 `token-helper://` 协议唤起不可靠，授权成功但应用收不到；应用发起授权时监听 `127.0.0.1` 随机端口 `/auth`，授权页跳该地址带一次性短码+state，应用校验 state 兑换、界面轮询结果；deeplink 保留兼容，监听失败回退 deeplink；服务端只允许 deeplink 或回环 redirect_uri，防短码外跳）；服务端为独立小服务 `server/token-helper-auth/`（不改 New API 官方源码、同域名反代、短码一次性短时效只存哈希），部署照抄 `docs/浏览器授权部署.md`（拉代码/环境变量/compose/反代/验证/排障）；**仓库文档绝不写服务器真实 IP 与隐私信息，一律占位符**（2026-12-27 用户定版）。**现行 New API 登录态（2026-12-28 真机根因）**：dashboard access token 只在浏览器内存（15 分钟 Bearer），refresh 为 HttpOnly cookie 且 Path=/api/user/auth，请求只带 `new_api_has_session=1` 提示 cookie、无 session cookie；授权页必须同源 `POST /api/user/auth/refresh` 换 access token 传 /confirm，服务端以 Bearer 调 /api/user/self 复核（Bearer 时不带 New-Api-User），旧版 cookie+New-Api-User 兼容保留；服务端变更后用户服务器必须重新部署小服务（命令见部署文档「更新小服务」），应用更新不含服务端。**账号页只留浏览器授权登录主按钮+平台地址（默认 `https://ai.silicogrove.com`），不设用户名/密码输入与密码登录入口（2026-12-28 用户定版：浏览器已有登录态，不需要在应用里填；后端密码登录接口可保留不用）**；浏览器未登录时授权页引导先在网页登录。粘贴 Key、网页一键唤起 `token-helper://configure` 保留回退。明文 Key 永不进 deeplink，收到 key 类参数直接拒绝。
- Grok Build（原 Cursor，2026-11-30 改名）一张卡一键配置（2026-12-27 用户定版，推翻旧「不修补客户端/Bridge 降级实验不自动启动」）：内部写终端版 `~/.grok/config.toml` 自定义模型保证可用 + **本地桥默认开启**（应用启动已有节点+Key 时自动拉起、一键配置时自动启动并修补桌面版；设置开关可手动关，关闭还原客户端指向官方并停桥；免费套餐/未登录同样可用，不写成实验功能）。桥监听 127.0.0.1 固定端口 18969，Connect-RPC/h2c 模拟后端（GetMe/AvailableModels/agent Run 翻译到用户节点）+ OpenAI 兼容代理端点，实例令牌校验，未知端点脱敏日志（不记 Key/令牌明文）。导向多策略按版本探测：bundle workbench JS 后端地址修补+product.json 校验和同步、state.vscdb 目标键组合（只快照目标键、事务、绝不整库拷贝）、settings.json、3.34+ 私有推理 TOML、≤3.33 启动参数；只改 backend 键会被客户端本地拦截（3.36.4 真机实测），不宣称单键可用。全部修补先备份（每次另存带时间戳历史快照）、「恢复原样」逐字还原（含解除拦截）；**state.vscdb 写入必须保 sqlite 存储类型**（文本键以 string 绑定写 text，blob 键原样 blob；以 []byte 写文本键会变 blob，客户端 storage 初始化 startsWith 失败弹 unable to open local storage，2026-12-27 真机根因，禁止再写坏用户库）；客户端运行中自动退出→修补/还原→自动重开（零手动，不要求用户手动退出）。桌面三件套手动填写已删除（零手动原则）。参考项目只参考行为、禁止抄代码；跟版维护与条款风险在界面小字明示。**严格判定（2026-12-28 真机假阳性定版）**：状态「已修补」必须双 workbench（desktop+glass）含本地地址且无官方残留+product.json 校验和一致+state 后端同指本地+settings（JSONC 容忍注释/尾逗号、损坏明确报错）/私有推理 TOML 生效全成立，否则界面逐项列明未生效，禁止 manifest 存在或单键本地报已修补；修补双文件都必须处理、官方地址形态变体全扫描（scheme/转义斜杠/默认端口/裸 host/正则转义）、残留报错回滚、校验和必须同步、写后复读校验，禁止部分成功报成功；新旧名统一同一安装对象（Grok Build 优先、应用目录与状态库同名配对）；自动重开直接启动二进制带 env（open -a 不传 env、私有推理 TOML 读不到）；桥日志 `~/.token-helper/logs/grok-bridge.jsonl` 启动即创建（零请求也可查）；客户端更新覆盖修补后应用启动自愈重跑（曾修补、桥开启、客户端未运行）。**参考实现对照补齐（2026-12-28 克隆 AI-Helper/Cursor-Byok-Community/AnyCursor/cursor-byok 本地逐文件对照，均 MIT 与本项目兼容，借鉴处代码注释保留版权声明）**：bundle 域名全集（api/api2-5/agent*.cursor.sh/api.cursor.com/origin/repo42，只换 api2 不够）+livePreviewUrl loopback 不算接管；state 路由键 applicationUser cursorCreds 全字段+cursorai/serverConfig 同步指向本地（只改 storedServerBackendUrl 不够）；本地账号 ultra+Google 签入类型；桥端点面（GetUsableModels 带 namedModelSectionIndex、GetDefaultModel、GetServerConfig、心跳/账号/用量 unary、BidiAppend+RunSSE 会话配对、AgentServerMessage 帧字段）；3.34+ 私有推理门控修补（engine 强制 forced/选择器解锁、daemon 团队启用+AdmitRun 本地准入、workbench readStored 强制，文件缺失跳过、形态未识别报错回滚，独立备份逐字还原；AnyCursor engine 模型目录注入未采用）。
- **侧边栏分类（2026-12-27 用户定版）**：接入（各平台一键接入：配置中心+8 工具卡）/ 工具（定制化工具，一键开关随时还原）/ 技能广场（画图等各类技能后续逐步上架，先空状态占位）/ 设置 / 使用日志；**五类互不互通、各自独立页面，点哪个右边只显示哪个，不做整页长滚动拼接（2026-12-27 用户定版，账号为左下入口独立页）**；左上名字、顶部状态条首位详细版本号、左下账号卡（余额+累计已用）、右上帮助问号不变。工具区首个工具「Claude 桌面端汉化」轻量补丁（2026-12-27 用户选定）：中文翻译 JSON 写入资源目录（ion-dist/i18n/zh-CN.json + resources/zh-CN.json，与 en-US 合并未译回退英文）+ 前端语言白名单加 zh-CN + config locale=zh-CN；不改 app.asar、不重签名；一键应用/一键还原、写前备份逐字还原、**自动退出 Claude→汉化→自动重开（零手动，不要求用户手动退出；系统授权/协议弹窗未确认时卡片明确状态+重试按钮重新触发）**、官方升级覆盖后可重跑；翻译资源来自 javaht/claude-desktop-zh-cn（MIT）运行时下发+本机缓存+署名文件，不复制其代码；覆盖主窗口/侧边栏/设置，系统菜单与在线页面可能仍英文，界面如实说明。**任何工具操作失败必须在卡片内明确报错原因，禁止静默无反应**（2026-12-27 真机反馈汉化点了没反应：错误只进日志区等于没提示）；汉化操作日志落 `~/.token-helper/logs/claude-zh.log`，写入前权限预检、写入后逐项校验（日志写明哪一项未过、错误信息列未生效项）。**macOS 应用管理权限（2026-12-28 真机）**：未授权时写 Claude.app 直接 operation not permitted 且 TCC 拒绝后系统不再弹窗，权限预检须在退出 Claude 之前，失败卡片引导「打开应用管理设置」跳转隐私与安全性→应用管理手动开启 token-helper 后重试；**白名单语言代码含数字（如 es-419）正则必须兼容**，同文件多处语言数组全部修补；Claude 4.29+ 前端为 ion-dist.asar 时（2026-12-28 真机日志定版修复，推翻旧「明确报错」）：自动解包到临时目录按目录布局修补（zh-CN 资源+en-US 合并兜底+白名单）后重打包（per-file SHA256 integrity、unpacked/executable 保留）、同步 Info.plist ElectronAsarIntegrity 头哈希与 Electron Framework 摘要槽并回读校验一致（不一致明确失败不报成功）、macOS ad-hoc 重签名必须 inside-out 保 entitlements（清洗受限键+加 disable-library-validation、hardened runtime options、identifier DR，移植 javaht MIT 机制）并 codesign --verify --deep --strict 校验，禁止 `codesign --deep --sign -` 剥 entitlements（2026-12-28 Claude 20.3155.1 汉化后 EXC_BREAKPOINT 启动崩溃真机根因）；原始 asar/Info.plist/摘要槽备份清单逐字还原；机制对照 javaht/claude-desktop-zh-cn 与 good9527/Claude-Desktop-Chinese（均 MIT）自实现。**混合兜底（2026-12-28 对比 javaht 与 good9527 后定版）**：javaht 式 zh-CN 资源+白名单+locale 之外，再把中文合并进 en-US.json（含 dynamic/en-US.json 若存在，参考 good9527 公开行为、不抄代码），白名单/locale 任一失效界面仍中文；原 en-US 备份还原逐字恢复；不做 good9527 式后台守护自愈（升级后用户重跑一键汉化）。两仓均 MIT，翻译资源仍用 javaht 下发+署名。
- 界面（2026-12-27 按用户参考图改版）：左侧导航（蓝紫渐变选中态，左下账号卡显示余额+累计已用）+ 顶部状态条 + 配置中心 + 工具卡片网格（副标题/状态徽标），深色海军蓝主视觉、浅色同步，深浅可切换（默认跟随系统）；窗口默认 1180x780、最小 900x620，可缩放/最大化/全屏，宽屏多列自适应不拉伸变形。
- **选分组自动建 Key + 手动配置中心（2026-12-28 用户定版，推翻配置中心折叠/顶部填 Key）**：授权登录后每张工具卡可选择平台分组，选完自动为该工具创建/复用专属令牌（名 `token-helper-<工具>`，已有复用、换组切换同一令牌不重复创建）并存为该工具专属 Key，用户不用自己配置 API Key，点一键配置即可；分组与令牌 ID 持久化可追溯。想手动配置 API Key 的在**设置页「配置中心」**统一配置：接入地址（第三方）、通用 API Key、默认模型/连通性测试、每工具专属 Key。未登录粘贴 Key 路径保留（配置中心填通用 Key）。
- **版本徽标更新入口**（2026-12-27 用户定版，2026-12-28 移顶部状态条首位）：顶部详细版本号，启动静默检查更新，有新版本时变橙色背景、点击打开下载页更新（走现有更新检查逻辑）；**更新入口只放顶部版本号**，底部/设置区不设「检查更新」入口（已有的一律移除）。
- **每工具默认模型（2026-12-27 用户定版）**：Claude Code/Claude 桌面端默认 `claude-sonnet-5-5`（Claude Sonnet 5.5，用户可改 Codex/GPT 等模型）；ChatGPT/Codex 默认 `gpt-6.2-sol`（GPT 6.2 Sol）；Gemini CLI 默认 `gemini-4-neon`（Gemini 4 Neon）；DeepSeek Harness 默认 `deepseek-flash`（DeepSeek V4.1 Flash 官方别名）；WorkBuddy/OpenCode/Grok Build（原 Cursor）默认 `gpt-6.2-sol`。每工具卡片可改模型并持久化（settings toolModels）。**默认模型优先级链（2026-12-28 用户定版）**：上述默认模型是最高优先级——拉模型列表后每工具先选自家默认，列表没有则按其余默认模型顺序回退（链序 Sonnet 5.5 → GPT 6.2 Sol → Gemini 4 Neon → DeepSeek V4.1 Flash → Kimi K3 → Grok 4.7 → GLM-5.3，如 Claude 无 Sonnet 5.5 只有 GPT 时选 GPT 6.2 Sol），全没有才回退列表首个并在界面提示；用户手动选的非默认模型保留不被链覆盖。模型家族默认 Kimi K3/Grok 4.7/GLM-5.3 在链内，ID 以拉到的模型列表模糊匹配为准（带前缀/后缀变体）。
- **每批次临时开发包（2026-12-27 用户定版）**：每个批次改完推送后，确认 dev 临时开发包 CI 完成，报告版本号+下载直链，用户在本地测试。
- 每工具专属 API Key（选分组自动建或设置配置中心手动填、钥匙串存储、脱敏标识；没填回退通用 Key；一键配置/测试/拉模型用专属 Key）。填 API Key 自动拉模型（2026-12-27 用户定版）：粘贴/输入 Key 防抖后自动拉取该节点全部模型填充下拉并选默认，登录取 Key、切换节点/分组同样触发，失败人话提示不阻塞。未登录只凭 Key 查余额（GET /api/usage/token/，优先 user_quota 账户余额、否则令牌额度），查不到静默不报错；登录走账号路径（令牌选 Key+切分组），两路径左下账号卡展示统一。
- **产品原则一（2026-12-27 用户定版）：工具差异内部消化，用户无感知。** 某工具连接方式再特殊，在 token-helper 里体验必须与其他工具一致：同一套卡片、同一种一键配置动作、同样的状态徽标与成功反馈；不拆成让用户选的卡、不把差异做成主流程分叉，细节只收进卡片展开面板的小字提示。其他工具同理。双名兼容（如 Grok Build（原 Cursor）新旧应用名/目录都探测）属内部消化，用户只见一张卡。
- **产品原则二（2026-12-27 用户定版）：所有的都应该是一键配置，而不是手动改。用户不会改，所以才有了这个工具。** 任何手动复制/填设置/导入步骤一律改内部自动完成（含 Grok 桌面三件套、Claude 桌面导入，均已删除手动引导）；最多提示重启客户端。做不到自动的明确报告原因，不把步骤甩给用户。逐工具核查界面文案，删除手动步骤引导。
- Claude 桌面端一键直写生效（2026-12-27，参考 cc-switch 公开行为）：直接写 3P profile（`Claude-3p/configLibrary/<uuid>.json` gateway 平键 + `_meta.json` appliedId + 主/3P 两处 `deploymentMode=3p`，合并保留 mcpServers/preferences）；`claude-*` 角色模型直连节点，非角色模型经本地桥映射角色名；备份/恢复逐字一致；只提示完全退出并重启客户端，不走 Developer Mode 手动步骤。
- CI 自动打包发布（2026-12-27 定版，提速同日）：push main 时单测与三平台打包（Windows amd64 / macOS universal / Linux amd64）并行、release 等两者都过（单测失败不发布），产物更新 Release 的 `dev` 滚动预发布；只改文档类文件（`**.md`/`docs/**`/`nodes.json`/`LICENSE`）不触发打包，tag 不受影响；push `v*` tag 发正式版 Release；均附 SHA256SUMS.txt。缓存（Go/npm/Wails CLI/appimagetool）与构建瘦身参数见 docs/ci-workflow.md。产物为安装包：Windows NSIS 安装程序（注册 `token-helper://` 协议）/ macOS DMG / Linux AppImage；打包逻辑在 `scripts/package.sh`，workflow 只调用脚本。
- 对外文档（2026-12-27 定版）：项目按开源产品运营。`README.md` 是英文产品介绍页（对外窗口：定位、功能、下载、快速开始、首次打开放行、隐私、FAQ、路线图），不堆技术细节，License 段原文不动；全部技术细节（架构、配置写入表、安全规则、本地开发、CI/签名、服务端对接、贡献规范）放仓库根目录中文 `develop.md`（README 英文、develop.md 中文，2026-12-27 用户定版）。行为变更时两处同步。
- 签名后置（2026-12-26 拍板）：先未签名小范围发布，不阻塞；已有付费 Apple Developer Program 会员，macOS 签名/公证配 secrets 即启用；Windows 倾向 Certum 3 年期云签名 OV，未购买。CI 签名步骤占位，secrets 未配自动跳过。

## 配置写入规则

- 合并写入：只改托管字段，保留用户其他设置、注释与手动添加的模型。
- 写前备份：首次修改前把原始配置快照到 `~/.token-helper/backups/<tool>/`，一键恢复回到接手前状态；重复配置不覆盖原始快照。**备份版本历史（2026-12-27 用户定版）**：每一次配置/重新配置/汉化/还原前都另存一个带时间戳的新备份版本到 `backups/<tool>/history/<时间戳>/`（记录工具、时间、操作、原文件清单），不覆盖旧版、每个备份可追溯；卡片「备份历史」可查看并恢复任意一版，恢复前当前状态也先另存一版；恢复原样只清首次快照、不删历史。
- 原子写：临时文件 + rename；解析失败时原文件保持不动并报错。
- TOML（Codex `config.toml`）与 `.env`（Gemini）用定向文本编辑保留注释与顺序，不引入会重排/丢注释的序列化库。

## Key 安全规则

- Key/会话/本地桥令牌/各工具专属 Key优先存系统钥匙串（go-keyring），不可用回退 `~/.token-helper/secrets.json` 0600 并在界面提示；`settings.json` 不含明文 Key；写入各工具配置文件的权限 0600。
- 日志、错误信息、探测结果永不回传/打印明文 Key；上游错误回显中的 Key 必须抹除。
- 节点测速不带 Key；连通性测试是真实最小流式请求（消耗极少量额度），开发与自动化测试一律用本地 mock，禁止用真实 Key 发付费请求。

## 验证要求

- **每次改完必须自检后才交付（2026-12-28 用户定版：「每次完了都要检查」）**：构建（go vet/go test/前端 build）全过、界面改动截图核对、关键路径单测/模拟验证覆盖本次改动，确认 dev 包版本号与产物后再报告；不让用户真机试错当测试，验证不了的如实说明证据等级。
- **开源复用（2026-12-28 用户定版）**：「如果你不知道怎么做，你就去把网上的开源能用的直接搬过来，然后把它作为底层复用一下。」许可证与本项目 MIT 兼容的开源代码可直接复用为底层并保留版权/许可声明，不必自己重写；不兼容的只借机制。

- `go test ./...`、`go vet ./...`、前端 `npm run build`（含 tsc）全过才可推送。
- 配置合并/备份恢复/各工具格式/模型与测试接口必须有单元测试覆盖（mock 上游）。
- 未在真实 Windows/macOS 上验证的打包与安装行为，报告时明说未验证，不许声称已打包成功。
