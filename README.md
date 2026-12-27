# token-helper

本地桌面助手：一键把 API 地址、API Key 和模型配置进主流 AI 工具，不用手改配置文件。

适用于拿到 API Key 后不知道怎么接进工具的用户：选节点 → 粘贴 Key → 选模型 → 点「一键配置」，写入前自动备份原配置，可一键恢复。

## 支持的工具

| 工具 | 配置位置 | 说明 |
|---|---|---|
| Claude Code | `~/.claude/settings.json` | 写入 `ANTHROPIC_BASE_URL` / `ANTHROPIC_AUTH_TOKEN` / `ANTHROPIC_MODEL` |
| Codex / ChatGPT 桌面端 | `~/.codex/config.toml` | 写入 `model_provider` 与 `[model_providers.token-helper]`（Responses 协议） |
| WorkBuddy | `~/.workbuddy/models.json` | 托管模型置顶，保留手动添加的模型；兼容 `~/.workbuddy-ai` |
| Gemini CLI | `~/.gemini/.env` | 写入 `GEMINI_API_KEY` / `GOOGLE_GEMINI_BASE_URL` |
| OpenCode | `~/.config/opencode/opencode.json` | 写入 `provider.token-helper` |
| Cursor | 本地 Bridge（`127.0.0.1`） | 在 Cursor 设置里把 Override OpenAI Base URL 指向 Bridge、API Key 填实例令牌 |

## 功能

- 预置 API 节点（推荐 / 备用）+ 节点测速；支持自定义任意第三方 API 地址（界面会提示 Key 将发往的域名）。
- 从 `/v1/models` 拉取模型列表选择，也可手动填写模型名。
- 连通性测试：按工具协议发最小流式请求（Anthropic Messages / OpenAI Responses / Chat Completions），返回首包耗时与可读错误。
- 合并写入：只改托管字段，保留用户其他设置与注释；写前备份到 `~/.token-helper/backups`，一键恢复原配置；原子写防中断损坏。
- Key 优先存系统钥匙串（macOS Keychain / Windows 凭据管理器），不可用时回退本机 0600 文件并在界面提示；不上传，日志与错误不打印明文 Key。
- 账号登录（可选）：登录平台账号看余额、选令牌自动填入或新建令牌；验证码/两步验证场景回退粘贴 Key。
- 网页一键唤起：控制台点「一键配置」通过一次性短码唤起应用自动填入（服务端对接规格见 `docs/服务端对接.md`，待平台实现）。
- 节点列表远程下发：应用从本仓库 `nodes.json` 拉取，失败回退内置节点。
- 更新检查：查 GitHub Releases 提示新版本并打开下载页。

## 下载

到仓库 **Releases** 下载对应平台的包：

| 平台 | 文件 |
|---|---|
| Windows（x64） | `token-helper-windows-amd64.zip` |
| macOS（Intel + Apple 芯片通用） | `token-helper-macos-universal.zip` |
| Linux（x64） | `token-helper-linux-amd64.tar.gz` |

`dev` 预发布是每次推送自动构建的最新开发版；`v*` 是正式版。附 `SHA256SUMS.txt` 可校验完整性。
Linux 运行依赖（Ubuntu 24.04）：`sudo apt install libgtk-3-0t64 libwebkit2gtk-4.1-0`。

## 开发

技术栈：Wails v2（Go）+ React/TypeScript，目标 Windows + macOS（Intel / Apple 芯片通用）+ Linux。

```bash
# 核心逻辑测试（mock 上游，不发真实请求）
go test ./...
go vet ./...

# 前端
cd frontend && npm install && npm run build

# 桌面开发 / 打包（需 Wails CLI 与对应平台工具链）
wails dev
wails build
```

项目规则见 `AGENTS.md`，决策台账与阶段计划见 `visions.md`，真机调试见 `docs/调试指南.md`，CI 构建说明见 `docs/ci-workflow.md`。

## 首次打开被系统拦截怎么办

当前版本尚未做代码签名，第一次打开时系统会弹警告，这是正常的，按下面点就行（只需一次）：

**Windows**：双击后弹出蓝色窗口「Windows 已保护你的电脑」→ 点左下角「更多信息」→ 再点「仍要运行」。

**macOS**：双击提示「无法打开，因为无法验证开发者」或「已损坏」时，二选一：
1. 打开「系统设置 → 隐私与安全性」，拉到下方找到 token-helper 被拦截的提示，点「仍要打开」，再确认一次；
2. 或打开「终端」，粘贴运行：`xattr -cr /Applications/token-helper.app`（路径按实际存放位置改），然后再双击打开。

请只从官方渠道下载，不要运行别人转发的不明安装包。

## License

This project is licensed under the PolyForm Noncommercial License 1.0.0.

Personal and non-commercial use is permitted under the terms of the license. Commercial use requires separate written authorization from the copyright holder.

本项目采用 PolyForm Noncommercial License 1.0.0 许可证。

允许个人及符合许可证规定的非商业用途。任何商业用途均须获得著作权人的单独书面授权。
