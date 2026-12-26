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
| Cursor | — | 第一版仅探测与引导；本地 Bridge 第二期提供 |

## 功能

- 预置 API 节点（推荐 / 备用）+ 节点测速；支持自定义任意第三方 API 地址（界面会提示 Key 将发往的域名）。
- 从 `/v1/models` 拉取模型列表选择，也可手动填写模型名。
- 连通性测试：按工具协议发最小流式请求（Anthropic Messages / OpenAI Responses / Chat Completions），返回首包耗时与可读错误。
- 合并写入：只改托管字段，保留用户其他设置与注释；写前备份到 `~/.token-helper/backups`，一键恢复原配置；原子写防中断损坏。
- Key 只保存在本机（`~/.token-helper/settings.json`，权限 0600），不上传；日志与错误不打印明文 Key。

## 开发

技术栈：Wails v2（Go）+ React/TypeScript，目标 Windows + macOS。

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

项目规则见 `AGENTS.md`，决策台账与阶段计划见 `visions.md`，CI 构建说明见 `docs/ci-workflow.md`。

## License

This project is licensed under the PolyForm Noncommercial License 1.0.0.

Personal and non-commercial use is permitted under the terms of the license. Commercial use requires separate written authorization from the copyright holder.

本项目采用 PolyForm Noncommercial License 1.0.0 许可证。

允许个人及符合许可证规定的非商业用途。任何商业用途均须获得著作权人的单独书面授权。
