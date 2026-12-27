# token-helper

<p align="center"><img src="docs/Code_Generated_Image%20(1).png" alt="token-helper logo" width="128" /></p>

**Connect your API key to your AI coding tools in one click — no config files to edit by hand.**

[![Release](https://img.shields.io/github/v/release/Rodert/token-helper?include_prereleases&label=release)](https://github.com/Rodert/token-helper/releases)
[![License](https://img.shields.io/badge/license-PolyForm%20Noncommercial%201.0.0-blue)](LICENSE)
[![Platforms](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey)](#download)

You got an API key. Now Claude Code wants one config file, Codex wants another, Grok Build (formerly Cursor) locks bring-your-own-key on free plans, and every tutorial assumes you already know where these files live. One wrong field and nothing works — and nothing tells you why.

token-helper is a small desktop app that does this step for you. Pick a server, paste your key, choose a model, click once. The tool is configured, your original settings are backed up, and you can undo everything with one click.

## Features

- **One-click setup** for Claude Code, Claude desktop, ChatGPT / Codex, Grok Build (formerly Cursor), WorkBuddy, DeepSeek Harness, Gemini CLI and OpenCode — the app detects what's installed on your machine.
- **Bring your key your way**: paste an API key, or use browser authorization sign-in — one click opens the platform page, you confirm in the browser, and balance, usage, token groups and your key arrive automatically. Password sign-in remains as a fallback.
- **Preset servers with speed test**: built-in API endpoints are measured so you can pick the fastest one. Prefer your own provider? Enter any custom base URL — bring your own endpoint.
- **Model picker**: the app fetches the model list from your endpoint, so you select a real model name instead of typing one from memory.
- **Safe by default**: before touching anything, your existing configuration is backed up. Only the fields token-helper manages are changed; your other settings and comments stay intact. One click restores everything to how it was.
- **Built-in connection test**: sends a minimal streaming request in each tool's own protocol and reports time-to-first-token, or a readable error if something is wrong.
- **Your key stays on your machine**: stored in the system keychain (macOS Keychain / Windows Credential Manager), never uploaded, never printed in logs.
- **Stays current**: server list updates remotely without a new download, and the app checks GitHub Releases for new versions.

## Supported tools

| Tool | What token-helper does |
|---|---|
| Claude Code | Points it at your endpoint with your key and chosen model |
| Claude desktop | Prepares the third-party inference (gateway) config to import once |
| ChatGPT / Codex | Adds token-helper as the model provider |
| Grok Build (formerly Cursor) | One click writes the terminal (TUI) custom-model config and connects the desktop app through a built-in local bridge (on by default, works on free / signed-out plans; can be turned off, restore returns the client to official) |
| DeepSeek Harness | Adds token-helper as a provider and sets it as the default model |
| WorkBuddy | Adds your models to the top of its model list, keeping models you added yourself |
| Gemini CLI | Sets your key and endpoint |
| OpenCode | Adds token-helper as a provider |

## Download

Grab the package for your platform from [Releases](https://github.com/Rodert/token-helper/releases):

| Platform | File |
|---|---|
| Windows (x64) | `token-helper-windows-amd64-installer.exe` |
| macOS (Intel + Apple silicon, universal) | `token-helper-macos-universal.dmg` |
| Linux (x64) | `token-helper-linux-amd64.AppImage` |

The `dev` pre-release is the latest build, updated automatically on every change; `v*` releases are stable versions. Each release includes `SHA256SUMS.txt` so you can verify your download.

Install: run the Windows installer; on macOS open the DMG and drag token-helper into Applications; on Linux `chmod +x token-helper-linux-amd64.AppImage` and run it (runtime dependencies on Ubuntu 24.04: `sudo apt install libgtk-3-0t64 libwebkit2gtk-4.1-0`).

## Quick start

1. Download and install token-helper (Windows installer / macOS DMG / Linux AppImage), then open it (see [First launch](#first-launch) if your system shows a warning).
2. Pick a server — run the speed test if you're not sure which one is fastest for you.
3. Paste your API key, or click browser authorization sign-in and confirm on the platform page.
4. Choose a model from the list the app fetches for you.
5. Find your tool in the list and click **One-click setup**.
6. Restart the tool and start using it. Use the built-in test if you want to confirm the connection first.

Changed your mind? Click **Restore** on the tool's card and its configuration goes back to exactly what it was before.

## First launch

Current builds are not code-signed yet, so your system will warn you the first time you open the app. This is expected, and you only need to do this once:

**Windows** — SmartScreen shows "Windows protected your PC". Click **More info**, then **Run anyway**.

**macOS** — If you see "cannot be opened because the developer cannot be verified" or "is damaged", either:

1. Open **System Settings → Privacy & Security**, scroll down to the token-helper message, and click **Open Anyway**; or
2. Open Terminal and run `xattr -cr /Applications/token-helper.app` (adjust the path if you put the app elsewhere), then open the app again.

Only download token-helper from this repository's Releases page — don't run copies forwarded by strangers.

## Privacy & security

- Your API key is stored locally in your operating system's keychain. If the keychain is unavailable, it falls back to a local file readable only by your user account, and the app tells you.
- The key is sent only to the endpoint you selected. If you enter a custom third-party endpoint, the app clearly shows which domain your key will go to before you confirm.
- Keys obtained by signing in to your account are only ever used with that platform's own endpoints.
- Logs, error messages and diagnostics never contain your key in plain text.
- Speed tests don't send your key at all. The connection test sends one minimal request to your endpoint (it uses a tiny amount of quota) so you can see a real result.

## FAQ

**Will it break my existing configuration?**
No. token-helper backs up your original configuration before the first change, merges only the fields it manages, and preserves your other settings and comments. **Restore** puts everything back.

**Where does my API key go?**
To the endpoint you picked, and nowhere else. It's stored in your system keychain on your own machine.

**How does Grok Build (formerly Cursor) work?** Same one click as every other tool. token-helper writes the terminal (TUI) custom-model config (`~/.grok/config.toml`) and starts a local bridge on `127.0.0.1:18969` that the desktop app is pointed to (reversible client patch, backed up first), so your own models work in the desktop app even on free or signed-out plans. The bridge is on by default and can be turned off in the tool card, which restores the client to the official backend; "restore" also removes the patch byte-for-byte. Note: this walks the edge of Grok Build's terms and may break when the client updates (re-run one-click setup after updates); the terminal config keeps working regardless.

**Which APIs can I use?**
The preset servers are ready to go. You can also enter any compatible third-party endpoint (base URL + key) — the app warns you which domain will receive your key.

**The sign-in asks for a captcha or two-factor code. What now?**
The app won't try to bypass verification. Just paste an API key instead — everything else works the same.

## Status & roadmap

token-helper is early software, actively developed and already usable for day-to-day setup. Honest status:

- ✅ One-click setup, backup/restore, account sign-in, Grok Build local bridge, three-platform installers
- 🔜 One-click launch from the web console (client ready, server side in progress)
- 🔜 Code signing for Windows and macOS, so first launch stops showing warnings
- ✅ Installer packages: Windows NSIS installer, macOS DMG, Linux AppImage

## Contributing

Bug reports and ideas are welcome via [Issues](https://github.com/Rodert/token-helper/issues). If you want to build from source or understand how it works inside, start with [develop.md](develop.md) (development guide, in Chinese).

## License

This project is licensed under the PolyForm Noncommercial License 1.0.0.

Personal and non-commercial use is permitted under the terms of the license. Commercial use requires separate written authorization from the copyright holder.

本项目采用 PolyForm Noncommercial License 1.0.0 许可证。

允许个人及符合许可证规定的非商业用途。任何商业用途均须获得著作权人的单独书面授权。
