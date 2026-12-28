# visions — 决策台账与阶段计划

## 产品定位

给自有 API 用户的本地桌面助手：下载打开 → 选节点 → 粘贴 Key → 选模型 → 点一下，自动把 Claude Code、Claude 桌面端、ChatGPT / Codex、WorkBuddy、DeepSeek Harness、Gemini CLI、OpenCode、Grok Build（原 Cursor）配置好并可测试连通，不用手改配置文件。不是通用供应商管理器（那是 cc-switch 的定位），核心是「我的用户不会接我的 API」。

参考项目（均 MIT，只参考配置格式/行为，不复制代码）：

- TF49/AI-Helper：Bob API 自有的一键配置工具，与本项目需求最接近（登录自动拿 Key、Cursor 本地 Bridge、余额用量）。
- farion1231/cc-switch：通用全能供应商管理器，只参考各工具配置文件格式。
- HuZhenhan/Cursor-Byok-Community、EngramLabs-si/AnyCursor、ApexGP/cursor-byok：Grok/Cursor 本地桥拦截处理机制借鉴（均 MIT，2026-12-28 查 LICENSE 核实），只借鉴行为自实现。

## 决策台账

| 日期 | 决策 | 说明 |
|---|---|---|
| 2026-12-28 | 本条提交 | 详细版本号位置定版：顶部状态条首位醒目完整显示不被盖，侧栏不再放版本徽标（推翻左上角品牌名下） |
| 2026-12-28 | 本条提交 | AGENTS 定版：每次改完必须自检（构建/单测/截图/关键路径）后才交付；MIT 兼容开源代码可直接复用为底层保留声明 |
| 2026-12-28 | 本条提交 | Claude 汉化 asar 布局修复（解包修补重打包+完整性哈希同步+ad-hoc 重签名+备份还原）+ 左上角详细版本号徽标溢出截断修复（品牌名下单独一行完整显示） |
| 2026-12-28 | Grok 桥拦截严格判定 | 真机 v3.36.4 卡片报已修补但打开仍拦截、桥零请求：根因状态 OR 假阳性+bundle 部分成功+自动重开无 env。定版严格判定（双 workbench 无残留+校验和+state+settings/TOML 全成立才报已修补、逐项列未生效）、变体全扫描、写后复读、统一安装对象、带 env 重开、桥日志启动即创建、更新后自愈；借鉴项目均 MIT 只借鉴机制 |
| 2026-12-28 | 本条提交 | 授权回跳改本地回环回调为主通道：真机授权成功但 macOS 未签名 deeplink 未被应用接收；应用监听 127.0.0.1 随机端口 /auth，授权页跳回环地址带短码+state，校验兑换后界面轮询，deeplink 兼容保留；服务端 redirect_uri 白名单（deeplink/回环），服务器小服务需重新部署 |
| 2026-12-27 | 本条提交 | 品牌 logo 定版（维护者上传 3 张同设计图至 docs/）：扁平透明版 `Code_Generated_Image (1).png` 为主 logo——应用图标（package.sh 内嵌 512px base64，DMG/NSIS/AppImage 自动生效）、界面左上角、README 顶部、favicon；带阴影版 `Code_Generated_Image.png` 留作展示/社交图；JPG 版留作不支持透明的场景。推送通道不支持二进制改名，三图暂保留原文件名，规范名映射 logo.png/logo-shadow.png/logo.jpg 待维护者网页端改名后同步引用 |
| 2026-12-27 | 本条提交 | 产品原则定版入 AGENTS：所有工具一键配置零手动（用户不会改才有此工具）、差异内部消化/双名兼容、桥默认开启非实验、版本徽标、配置中心折叠、专属 Key——逐条核对实现一致 |
| 2026-12-27 | 本条提交 | 工具卡官方 logo（simple-icons CC0：Claude Code/Claude 桌面端/Cursor/DeepSeek/Gemini/OpenCode；@lobehub/icons MIT：OpenAI；WorkBuddy 无可再分发图标源用品牌绿字母标兜底，内嵌 SVG 离线可用）；账号入口移侧边栏左下角（登录后头像/用户名+余额）；右上角帮助问号面板（步骤/FAQ/调试指南）；左上角应用名跟版本号，版本升 0.3.0（core.Version 单一来源，wails.json 同步）；深浅模式截图核查 |
| 2026-12-27 | 本条提交 | 界面二次简化（导航开始/工具/账号/设置、撤 Grok Build 独立专区回归工具卡、去概览重复、状态条精简）+ 产品原则「差异内部消化，用户无感知」入 AGENTS；Grok Build（原 Cursor）一键配置内部写终端版 ~/.grok/config.toml（合并保留原段、备份恢复、单测）+ 备桌面三件套，套餐锁提示收进卡片面板 |
| 2026-12-27 | `1583e05` | 界面改版（侧边栏+状态条+卡片网格、深浅色、最大化/全屏）；Cursor 更名 Grok Build（原 Cursor）双名、直连公网节点（本地桥默认开启见后续决策） |
| 2026-12-27 | 本条提交 | 界面二次简化（导航精简为开始/工具/账号/设置、去掉概览重复区、状态条只留关键信息）+ 产品原则「工具差异内部消化，用户无感知」写入 AGENTS：Grok Build（原 Cursor）撤独立专区回归工具卡，一键配置内部写终端版 ~/.grok/config.toml 保证可用（不受桌面套餐锁）+ 备桌面三件套，套餐锁等细节收进卡片面板小字；README/调试指南/develop 同步 |
| 2026-12-28 | 许可证放开为 MIT（推翻 PolyForm Noncommercial） | 用户定版「开源兼容性直接改到最开放，后面要给大家用」；LICENSE 全文、README 徽标与 License 段、AGENTS/develop 同步，非商业/商用须授权说法全部删除 |
| 2026-12-26 | 默认自有 API + 预留第三方 | 预置 `ai.chongplus.plus`（高速节点）、`api.chongplus.plus`（主节点）；可填任意第三方 Base URL + Key，界面提示 Key 发往域名 |
| 2026-12-26 | 节点远程下发启用 | 默认从本仓库 `nodes.json` 拉取（raw.githubusercontent），改仓库文件即更新节点；可覆盖/关闭，失败回退内置 |
| 2026-12-28 | 默认模型优先级链（推翻不存在回退首个） | 用户定版：昨天那波默认模型最高优先级。每工具先选自家默认（Claude Sonnet 5.5/Codex GPT 6.2 Sol/Gemini 4 Neon/DeepSeek V4.1 Flash），列表没有按链序回退其余默认（Sonnet 5.5→GPT 6.2 Sol→Gemini 4 Neon→DeepSeek Flash→Kimi K3→Grok 4.7→GLM-5.3，如 Claude 无 Sonnet 选 GPT 6.2），全没有才回退首个并提示；手动选的非默认模型保留；前后端同序、模糊匹配变体 |
| 2026-12-27 | 浏览器授权登录定版 | 基于用户 New API 平台（默认 https://ai.silicogrove.com，平台/授权路径可配置）：点登录开授权页带 state，网页确认跳 token-helper://auth 一次性短码，校验 state 兑换会话/Key/余额/分组；服务端独立小服务 server/token-helper-auth（不改官方源码、同域名反代、短码哈希一次性限流）待部署验证；账号页只留浏览器授权主按钮+平台地址、无用户名/密码入口（2026-12-28 定版，浏览器已有登录态；未登录授权页引导网页登录），粘贴 Key/网页唤起回退 |
| 2026-12-27 | Grok Build 本地桥默认开启（推翻旧决策） | 用户定版：「配置启动就直接默认把桥开启，用户想关可手动关，不写成实验功能；免费/未登录也要能用」。一张卡一键配置：终端版 ~/.grok/config.toml 保底 + 本地桥 127.0.0.1:18969 默认开启（启动/一键配置自动拉起，开关手动关并还原官方）+ 多策略修补桌面版（bundle JS+校验和、state.vscdb 目标键组合、settings、私有推理 TOML、旧版启动参数）。真机 3.36.4 只改 backend 键被本地拦截零请求，单键不够；拦截绕过组合证据来自公开教程行为，真机验证待日志迭代。恢复原样逐字还原 |
| 2026-12-27 | 界面改版+二次简化 | 左侧导航（开始/工具/账号/设置）+ 顶部状态条 + 工具卡片网格，深浅色可切换；窗口 1180x780 可缩放/最大化/全屏，宽屏多列自适应（参考 cc-switch/AI-Helper 布局语言，不复制代码）；用户反馈太乱后撤 Grok 独立专区、去概览重复、降信息密度 |
| 2026-12-26 | Wails v2（Go）+ React/TS | 与 wxbot 同栈；Windows + macOS；简体中文界面 |
| 2026-12-26 | TOML/.env 定向文本编辑 | 保留注释与顺序，不引入丢注释的序列化库 |
| 2026-12-26 | 钥匙串存 Key | go-keyring 优先，失败回退 0600 文件并界面提示；settings.json 无明文 |
| 2026-12-27 | CI 自动打包三平台进 Release | push main 更新 dev 滚动预发布，v* tag 发正式版；Windows amd64 / macOS universal（Intel+Apple）/ Linux amd64 + SHA256SUMS；workflow 已手动添加（89aff31），与 docs/ci-workflow.md 一致 |
| 2026-12-26 | 签名后置、先小范围未签名发布 | 已有付费 Apple Developer Program 会员，macOS 签名/公证配 secrets 即启用；Windows 倾向 Certum 3 年期云签名 OV，未购买；CI 签名占位跳过不阻塞 |
| 2026-12-27 | README 英文产品页 + develop.md 中文开发文档 | 项目按开源产品运营：README 英文是对外窗口（产品介绍/下载/快速开始/FAQ，不堆技术细节，License 段原文不动），技术细节全部进根目录中文 develop.md |
| 2026-12-27 | 产物改安装包 | Windows NSIS 安装程序（注册 `token-helper://` 协议）/ macOS DMG / Linux AppImage，替代 zip/tar 压缩包；打包逻辑抽到 `scripts/package.sh`，workflow 只调用脚本，改打包不用改 workflow |
| 2026-12-27 | 对外英文 | commit message、README、Release 说明等对外文案用英文；内部文档 develop.md/visions.md/AGENTS.md 中文保留。历史中文 commit 不改写，本轮逐文件英文 commit 强更新一版 |

## 变更记录
- 2026-12-28 本条提交：Claude 汉化启动崩溃修复（20.3155.1 EXC_BREAKPOINT）——重签名改 inside-out 保 entitlements（清洗受限/provisioning 键+disable-library-validation+hardened runtime+identifier DR，移植 javaht MIT）+ codesign verify strict；asar 完整性回读校验（plist 字典+Framework 摘要槽一致才报成功，解析失败明确中止）；版本号顶部状态条首位已随 42b8d46 同批。
- 2026-12-28 本条提交：详细版本号移顶部状态条首位醒目显示（用户定版「放到明显位置、不要每次都盖住」），侧栏品牌区撤版本徽标；顶部版本号完整不截断、有新版本变橙点击更新，截图自检。
- 2026-12-28 本条提交：克隆参考项目（AI-Helper/Cursor-Byok-Community/AnyCursor/cursor-byok，均 MIT）本地逐文件对照补齐 Grok 桥缺口——bundle 域名全集、state cursorCreds 路由+serverConfig、ultra 账号、桥端点面（GetUsableModels/DefaultModel/ServerConfig/unary/BidiAppend+RunSSE）、3.34+ 私有推理门控修补（engine/daemon/workbench）；借鉴处保留版权声明，AnyCursor engine 目录注入未采用。
- 2026-12-28 本条提交：Grok Build 桥拦截修复——严格状态判定（双 workbench 含本地无官方残留+product.json 校验和一致+state 同指本地+settings/TOML 生效才报已修补，界面逐项列未生效）、bundle 双文件必处理+地址形态变体扫描+残留报错回滚+校验和强制同步+写后复读、settings JSONC 支持/损坏报错、TOML 失败报错回滚、自动重开带 env、新旧名统一安装对象、桥日志启动即创建、客户端更新后自愈；假阳性回归单测覆盖。借鉴 HuZhenhan/Cursor-Byok-Community、EngramLabs-si/AnyCursor（均 MIT）机制自实现。
- 2026-12-28 本条提交：默认模型优先级链（用户定版）——每工具默认最高优先，列表没有按链序回退其余默认模型（Claude 无 Sonnet 5.5 选 GPT 6.2 Sol），全没有才回退首个并提示；后端 ResolveModelInList 与前端拉模型选择同序实现、单测覆盖链序/手动保留/模糊变体。
- 2026-12-28 本条提交：选分组自动建 Key + 接入点固定（用户定版）——授权登录后每卡选平台分组自动创建/复用该工具专属令牌 Key（名 token-helper-<工具>、换组切换不重复创建、分组/令牌 ID 持久化），不用用户填 Key；手动配置统一移设置页「配置中心」（第三方接入地址/通用 Key/默认模型测试/每工具专属 Key）；接入点固定 https://ai.silicogrove.com、接入页不展示节点选择（旧 chongplus 节点存值失效、远程 nodes 下发默认关）；未登录粘贴 Key 保留。
- 2026-12-28 本条提交：汉化混合兜底（对比 javaht 白名单式与 good9527 合并 en-US 式后采用两者结合）：中文同时合并进 en-US.json/dynamic，白名单未命中不判失败、界面仍中文，还原逐字恢复原 en-US。
- 2026-12-28 本条提交：账号区简化——只留浏览器授权登录主按钮+平台地址（默认 https://ai.silicogrove.com），去掉用户名/密码输入与密码登录入口（浏览器已有登录态，未登录授权页引导网页登录；后端接口保留不用）；帮助文案与 develop/服务端对接同步。
- 2026-12-28 本条提交：浏览器授权识别登录态修复（真机：已登录仍显示未登录、confirm 401、请求只有 new_api_has_session=1）——现行 New API 登录态为内存 Bearer + HttpOnly refresh cookie（Path=/api/user/auth），授权页同源 POST /api/user/auth/refresh 换 access token 传 confirm，服务端 Bearer 复核 /api/user/self 并把 access_token 随会话兑换给应用查余额/分组，旧 cookie 方式兼容；部署文档补「更新小服务」照抄命令（服务端变更须在用户服务器重新部署）。
- 2026-12-28 本条提交：Claude 汉化真机日志修复——白名单正则漏 es-419 数字语言代码致修补未命中（兼容数字/单引号/多处数组，扫描与修补落日志）；macOS 应用管理权限未授予时 probe 直接失败且不弹窗，预检提前到退出 Claude 前、卡片「打开应用管理设置」跳转 Privacy_AppBundles 引导手动开启后重试；校验逐项落日志且错误列明未生效项；ion-dist.asar 布局明确报错不误写目录。
- 2026-12-27 本条提交：详细版本号完整露出（v0.3.1-dev.<run>+<commit>，左上角不截断，设置/日志页构建信息）；Grok storage 损坏根因修复——state.vscdb 文本键误写 blob 致客户端 startsWith 失败，改保存储类型写回（旧快照还原顺带修复）、自动退出 Cursor→配置→自动重开、每次写入带时间戳历史快照。
- 2026-12-27 备份版本历史定版：每次配置/重新配置/汉化/还原前另存带时间戳备份版本（backups/<tool>/history/，工具/时间/操作/文件清单），不覆盖旧版、可追溯；卡片「备份历史」恢复任意一版（恢复前当前状态先另存）；首次快照保留，恢复原样不删历史。
- 2026-12-27 平台地址迁移修正：浏览器授权平台 URL 默认 https://ai.silicogrove.com，旧版已存 chongplus 节点地址启动自动迁移覆盖，用户手动改的其他地址不动。

每次推送批次在此追加一条（日期倒序）：日期、commit 短号、改了什么。

- 2026-12-27 本条提交：每工具默认模型（Claude Sonnet 5.5 / GPT 6.2 Sol / Gemini 4 Neon / DeepSeek V4.1 Flash deepseek-flash），卡片可改、回退提示。

| 日期 | Commit | 变更 |
| 2026-12-27 | 本条提交 | Claude 汉化假阳性修复（真机截图：显示已汉化但界面全英文）：白名单修补改递归 ion-dist 子目录且见 zh-CN 字符串不再误判、检测标准=中文资源+locale+白名单数组含 zh-CN 三者齐全、已写入未生效明确提示重新汉化、主/3P 两 profile 同设 locale、macOS App 管理权限弹窗提示 |
| 2026-12-27 | 本条提交 | Claude 汉化零手动：自动退出 Claude→汉化→自动重开（还原同理），不再要求用户手动退出；系统授权/协议弹窗未确认时卡片明确提示+「重试汉化」按钮可重新触发 |
| 2026-12-27 | 本条提交 | Claude 汉化点击无反应修复（真机反馈）：根因错误只写使用日志区、工具卡无任何提示（运行中拒绝/下载失败/无写入权限均静默）；卡片内即时状态+成功/失败明确报错、后端日志 ~/.token-helper/logs/claude-zh.log、写入权限预检、下载失败带原因、写入后校验、运行检测收紧；失败路径单测 |
| 2026-12-27 | 本条提交 | ChatGPT/Codex 卡 logo 修正（用户定版）：白色背景+黑色线条结形（推翻上一批浅薄荷底青绿）；Gemini 卡 logo 按用户参考图改 2025 版彩虹渐变四角星（红上/黄左/绿下/蓝右）白底重绘内嵌 SVG；白底加内描边，深浅模式均清晰；截图验证 |
| 2026-12-27 | 本条提交 | 侧边栏分类定版：接入/工具/技能广场/设置/使用日志（接入保持配置中心+8卡，技能广场空状态占位后续逐步上架，设置/日志拆分归位）；工具区首个工具 Claude 桌面端汉化轻量补丁（中文 JSON 写资源目录+语言白名单 zh-CN+config locale，不改 app.asar 不重签名，一键应用/还原、备份、运行中拒绝、升级后可重跑；翻译资源 javaht/claude-desktop-zh-cn MIT 运行时下发+缓存+署名）；AGENTS 新增每批次临时开发包规则（推送后确认 dev CI 完成、报版本号+三平台直链供本地测试） |
| 2026-12-27 | 本条提交 | 工具卡 logo 调整（用户定版）：ChatGPT/Codex 改浅色（浅薄荷底+青绿结形）、Gemini 改官方原色调（浅底+蓝紫粉渐变星形）、WorkBuddy 换官方应用图标形象（腾讯 WorkBuddy 青绿渐变猫头，按官方图标重绘内嵌 SVG 离线可用，商标仅指代识别）；深浅模式截图验证 |
| 2026-12-27 | 本条提交 | 版本号规则：dev 打包自动注入 v<基础小版本>-dev.<CI run number>（当前基础 0.3.1，如 v0.3.1-dev.42），tag 正式版用 tag 版本，本地打包日期时分后缀；core.Version 改 var 由 package.sh -ldflags -X 注入，界面左上角/--version 一致；AGENTS 定版每批次交付报告版本号 |
| 2026-12-27 | 本条提交 | 浏览器授权部署文档 docs/浏览器授权部署.md（照抄步骤：拉代码/环境变量/docker compose/Nginx·Caddy·Tunnel 反代/验证/排障，全占位符不写真实 IP 与隐私；全仓排查无真实 IP/隐私泄漏）+ AGENTS 部署指针与隐私红线 |
| 2026-12-27 | 本条提交 | 浏览器授权登录（New API 平台，默认 ai.silicogrove.com 可配置）：state 防重放、token-helper://auth 一次性短码兑换会话/Key、登录后余额/累计/切分组/自动填 Key 拉模型；服务端交付物 server/token-helper-auth（授权页+短码签发/兑换+New API 会话对接、Docker/反代部署说明、单测），不改官方源码；密码登录与粘贴 Key 回退保留 |
| 2026-12-27 | 本条提交 | Grok Build 本地桥正式集成：默认开启（启动/一键配置自动拉起，手动关还原官方）、固定端口 18969、Connect-RPC/h2c 模拟后端（GetMe/AvailableModels/Run 翻译+工具调用）、多策略修补（bundle JS+product.json 校验和、state.vscdb 目标键快照事务、settings、私有推理 TOML、旧版启动参数）、一键逐字还原、未知端点脱敏日志；modernc.org/sqlite 纯 Go 驱动（+约 4.4MB）；界面删实验文案、版本徽标橙色点击更新（入口只在左上角、底部无检查更新）、配置中心与节点默认折叠（API Key 常显）、每工具专属 Key（折叠输入/无则用通用/脱敏标识）、Claude 桌面一键直写 3P profile（删手动导入）、全工具零手动原则入 AGENTS |
| 2026-12-27 | 本条提交 | CI 打包提速：test 与 build 并行（release 等两者，单测失败不发布）、test 去 GTK/WebKit apt 只跑 ./internal/...、apt 只剩 Linux build 一次（--no-install-recommends 免 update）、setup-go 缓存、Wails CLI/appimagetool actions/cache、Windows 先查预装 NSIS、package.sh wails build 加 -m -nosyncgomod -skipbindings -trimpath -ldflags "-s -w"、前端 npm ci、paths-ignore 文档类 push 不打包（tag 不受影响）、artifact compression-level 0、release 稀疏检出；新版 workflow 待维护者手动粘贴更新（docs/ci-workflow.md 已同步逐字一致） |
| 2026-12-27 | 本条提交 | 界面按用户参考图改版（深色海军蓝主视觉/蓝紫渐变选中态/配置中心三步/工具卡副标题与状态徽标/重新配置橙色/绿色连通性测试/左下账号卡余额+累计）；填 API Key 防抖自动拉取全部模型（登录取 Key、切换节点/分组同样触发，失败人话提示）；未登录只凭 Key 查余额（GET /api/usage/token/，优先 user_quota 账户余额、否则令牌额度，查不到静默），与登录路径展示统一 |
| 2026-12-27 | 本条提交 | 账号登录增强：余额+累计已用按平台币种显示（/api/status quota_display_type，人民币 ¥ 不误标 $）；登录后自动填首个令牌 Key+拉模型直达工具一键配置；令牌分组切换（GET /api/user/self/groups + PUT /api/token/ 保留原有限制字段），切换后刷新模型并提示重新一键配置（Codex 多分组） |
| 2026-12-27 | 本条提交 | 补齐工具清单：新增 Claude 桌面端卡（内部生成第三方推理 gateway 导入配置+一键复制引导，不误写 MCP 配置，测试走 anthropic-messages）、DeepSeek Harness 卡（`~/.dsh` cordis.patch.yml provider + agent-default-model + .credentials.yaml refs，双文件备份恢复）；ChatGPT/Codex 共用 `~/.codex/config.toml` 保持一张卡改名「ChatGPT / Codex」。差异内部消化、用户无感知 |
| 2026-12-27 | 本条提交 | 节点改名：`ai.chongplus.plus` 显示名「高速节点」、`api.chongplus.plus` 显示名「主节点」（原推荐/备用），nodes.json/前端内置/后端预设/文档同步，默认选中不变 |
| 2026-12-27 | 本条提交 | 发布逻辑抽到 `scripts/release.sh`（校验和/发布/旧资产白名单自动清理，workflow 只调用脚本）；维护者手动更新 workflow 后，dev 预发布旧 zip/tar.gz 资产将被自动清掉。规则新增：每次 push 后助手问用户是否打 `v*` tag 发正式版（tag 用户手动打） |
| 2026-12-27 | `f2b6546` | 维护者手动更新 `.github/workflows/build.yml` 至安装包版（`26b3766`）；本条推送重新触发安装包 CI，Run #15 全绿，dev 预发布更新为三平台安装包（英文说明） |
| 2026-12-27 | `a3f821e` | 仓库纪律新增：一个批次全部改完再 push，不逐文件推送（反复触发 CI 取消打包） |
| 2026-12-27 | `7c0718c`–`00f8325` | 文档定版（README 英文产品页、develop.md 中文）、安装包产物（NSIS/DMG/AppImage + `scripts/package.sh`）、Release 说明英文、逐文件英文 commit 强更新一版 |
| 2026-12-27 | `79a1f03` | 第二期：Cursor Bridge、账号登录、钥匙串、deeplink、节点下发、更新检查、调试指南 + CI 三平台自动打包文档 |
| 2026-12-27 | `89aff31` | 维护者手动添加 `.github/workflows/build.yml`（CI 自动打包发布启用） |
| 2026-12-26 | `da8df6a` | MVP：一键配置 Claude Code/Codex/WorkBuddy/Gemini CLI/OpenCode、备份恢复、节点测速、模型拉取、连通性测试 |
| 2026-12-26 | `30831d4` | 改用 PolyForm Noncommercial License 1.0.0，README 写入 License 段 |

## 第一期（MVP，本次交付）

- 工具探测 + 一键配置（合并写入、写前备份 `~/.token-helper/backups`、原子写、一键恢复）：
  Claude Code、Codex / ChatGPT 桌面端、WorkBuddy（兼容 `~/.workbuddy-ai`）、Gemini CLI、OpenCode；Grok Build（原 Cursor）探测 + 直连引导。
- 节点选择（2 预置 + 自定义）、测速（不带 Key）、模型列表拉取、按协议最小流式连通性测试（Anthropic Messages / OpenAI Responses / Chat Completions）。
- 前端：工具卡片矩阵、配置面板、操作日志。
- CI workflow 见 `docs/ci-workflow.md`，已手动添加进仓库（89aff31）。

## 第二期（2026-12-26 已实现，待真机验证）

- Grok Build（原 Cursor）本地桥正式集成（2026-12-27）：默认开启、可手动关、免费/未登录可用；Connect-RPC/h2c 模拟后端 + OpenAI 代理 + 多策略客户端修补 + 一键逐字还原。协议字段为尽力实现，未知端点脱敏日志供真机跟版迭代（见 develop.md 证据等级）。
- 浏览器授权登录 + 网页一键唤起：state 校验、deeplink 解析（拒绝明文 Key 参数）、一次性短码兑换会话/Key；服务端小服务 `server/token-helper-auth/` 已交付待部署（规格 `docs/服务端对接.md`）。
- 账号登录自动拿 Key、余额查看（New API 风格接口；验证码/2FA 回退粘贴 Key）。
- 系统钥匙串存 Key/会话/令牌，失败回退 0600 文件。
- 节点远程下发默认启用（仓库 `nodes.json`）。
- 更新检查（GitHub Releases 提示 + 打开下载页，不做静默自更新）。

## 待办（不阻塞小范围发布）

- 平台部署 `server/token-helper-auth/`（同域名反代两条路径）并真机验证浏览器授权全流程；控制台「一键配置」按钮可选。
- 签名：macOS 配 secrets 启用签名+公证（会员已有）；Windows 购买 Certum 云签名 OV 后填 secrets。
- Windows/macOS/Linux 真机打包与各客户端实测（`docs/调试指南.md` 清单）。
- CI 首次运行验证：Actions 手动跑一次，确认 dev 预发布三平台产物齐全（见 `docs/ci-workflow.md` 首次验证）。

## 验证记录

| 日期 | 内容 | 结果 |
|---|---|---|
| 2026-12-28 | 本条提交 | 许可证 PolyForm Noncommercial 1.0.0 → MIT 全面放开（LICENSE/README/AGENTS/develop/visions 同步） |
| 2026-12-27 | 本条提交 | 侧边栏分页：接入/工具/技能广场/设置/使用日志各自独立页面，点哪个右边只显示哪个，不再整页长滚动拼接（账号左下入口独立页）；五页截图验证 |
| 2026-12-26 | `go test ./...`（配置合并/备份恢复/各工具格式/mock 模型与测试接口/节点回退/权限） | 见推送报告 |
| 2026-12-26 | `go vet ./...`、前端 tsc + vite build | 见推送报告 |
| 2026-12-26 | 第二期单测（Bridge/短码/账号/钥匙串/节点/更新/边界，mock） | 见推送报告 |
| — | Windows/macOS 真机打包、真实客户端、签名公证 | 未验证（Linux VM 环境），待 CI/真机；签名后置不阻塞 |
