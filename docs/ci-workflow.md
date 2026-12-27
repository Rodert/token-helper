# CI 自动打包与发布（已启用）

`.github/workflows/build.yml` 已由维护者手动添加到仓库（提交 `89aff31`，推送通道无 workflows 权限，故走手动添加）。
本文嵌入的 YAML 与仓库内文件**逐字一致**，供对照；要改 CI 时两处同步修改（workflow 文件仍需维护者手动提交）。
打包逻辑在仓库脚本 `scripts/package.sh`、发布逻辑（校验和、发布、旧资产清理）在 `scripts/release.sh` 里，workflow 只调用脚本——以后改打包或发布方式只改脚本，不用再动 workflow。

## 触发与发布规则（2026-12-27 定版）

| 触发 | 做什么 | 产物去哪 |
|---|---|---|
| push 到 `main` | 单测与三平台打包**并行**，release 等两者都过 | 更新 Release 里的 **`dev` 滚动预发布**（覆盖旧产物，不新建） |
| push `v*` tag（如 `v0.3.0`） | 同上（tag 不受 paths-ignore 影响） | 新建对应**正式版 Release** |
| 只改文档的 push（`**.md`、`docs/**`、`nodes.json`、`LICENSE`） | 不触发打包 | — |
| Actions 页面手动触发 | 同上 | `dev` 预发布（在 tag 上手动则发正式版） |

- 三平台安装包：`token-helper-windows-amd64-installer.exe`（NSIS 安装程序，注册 `token-helper://` 协议）、`token-helper-macos-universal.dmg`（Intel + Apple 芯片通用，内含 .app 与 Applications 快捷方式）、`token-helper-linux-amd64.AppImage`，附 `SHA256SUMS.txt` 校验文件。
- Release 标题与说明为英文（对外文案英文规则）。
- 发布后自动清理旧资产：`scripts/release.sh` 上传新产物后删除 Release 中不在当前产物清单内的 `token-helper-*` 旧资产（如旧 zip/tar.gz）；非 `token-helper-` 前缀的手动上传文件不动，清理失败只警告不阻塞发布。
- 提速（2026-12-27）：test 与 build 并行、release 同时等两者（单测失败仍不发布）；test 只跑前端构建（tsc）+ `go vet`/`go test ./internal/...`，不再装 GTK/WebKit（根包由 build 矩阵编译），apt 只在 Linux build 跑一次且 `--no-install-recommends`、免 `apt-get update`（失败才回退 update）；setup-go 开模块/构建缓存；Wails CLI 二进制与 appimagetool 用 actions/cache 缓存（key 含版本+OS+架构）；Windows 先查 runner 预装 NSIS 路径、找不到才 choco；`scripts/package.sh` 的 wails build 带 `-m -nosyncgomod -skipbindings -trimpath -ldflags "-s -w"`（前端不 import wailsjs 故可跳绑定生成）；前端安装用 `npm ci`；artifact 上传 `compression-level: 0`；release job 稀疏检出只取 `scripts/`。
- Linux 构建：ubuntu-latest + `libgtk-3-dev libwebkit2gtk-4.1-dev` + `-tags webkit2_41`（Ubuntu 24.04 起 WebKitGTK 只有 4.1 API）；AppImage 用 appimagetool `--appimage-extract-and-run` 打包（免 FUSE）。
- Go 版本走 `go-version-file: go.mod`，Wails CLI 锁定 `v2.17.4` 与 go.mod 一致，Node 24。
- 签名后置：签名步骤在 `scripts/package.sh` 里占位（Windows 签安装包 exe、macOS 签 .app 后打 DMG），secrets 未配置自动跳过、未签名照常发布；macOS 已有 Apple Developer Program 会员，配好 secrets 即自动签名+公证；Windows 倾向 Certum 3 年期云签名 OV，购买后填 secrets。
- Linux 运行依赖（Ubuntu 24.04）：`sudo apt install libgtk-3-0t64 libwebkit2gtk-4.1-0`，AppImage 需 `chmod +x` 后运行。

## 首次验证

1. 打开仓库 **Actions** 页，确认 `build` workflow 已出现；手动 **Run workflow** 跑一次（或随便 push 一次 main）。
2. `test` 与 `build`（三平台矩阵）并行变绿，最后 `release` 变绿。
3. 打开仓库 **Releases**，应看到 `dev` 预发布，内含三平台安装包 + `SHA256SUMS.txt`。
4. 发正式版：打 tag 推送，如 `git tag v0.3.0 && git push origin v0.3.0`，等 Actions 跑完，Releases 里出现 `v0.3.0` 正式版。
5. 任一平台 job 失败：点进日志看失败步骤；测试失败不会打包、不会更新 Release，这是预期保护。

## workflow 原文（与 `.github/workflows/build.yml` 一致）

```yaml
name: build

# Every push to main: tests and the Windows / macOS universal / Linux installer
# builds run in parallel; the release job waits for both, so a failing test
# still blocks publishing. Docs-only pushes (paths-ignore) skip the build;
# tag pushes are not affected by path filters.
# Pushing a v* tag (e.g. v1.0.0): same build, artifacts go to that formal release
# Can also be triggered manually from the Actions tab (workflow_dispatch)
# Packaging logic lives in scripts/package.sh and release logic (checksums,
# publishing, stale-asset cleanup) in scripts/release.sh; this workflow only
# calls them, so changing either does not require editing this file.

on:
  push:
    branches: [main]
    tags: ["v*"]
    paths-ignore:
      - "**.md"
      - "docs/**"
      - "nodes.json"
      - "LICENSE"
  workflow_dispatch:

permissions:
  contents: write

concurrency:
  group: build-${{ github.ref }}
  cancel-in-progress: true

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true
          cache-dependency-path: go.sum
      - uses: actions/setup-node@v4
        with:
          node-version: 24
          cache: npm
          cache-dependency-path: frontend/package-lock.json
      # No GTK/WebKit apt install here: vet/test cover ./internal/... only
      # (the root package embeds the frontend and links WebKit; it is compiled
      # by the build matrix, and release waits for both jobs). The frontend
      # build below still type-checks the UI with tsc.
      - name: Frontend build (tsc + vite)
        working-directory: frontend
        run: |
          npm ci
          npm run build
      - name: Go vet and unit tests
        run: |
          go vet ./internal/...
          go test ./internal/...

  build:
    strategy:
      fail-fast: false
      matrix:
        include:
          - os: windows-latest
            platform: windows/amd64
            asset: token-helper-windows-amd64-installer.exe
          - os: macos-latest
            platform: darwin/universal
            asset: token-helper-macos-universal.dmg
          - os: ubuntu-latest
            platform: linux/amd64
            asset: token-helper-linux-amd64.AppImage
    runs-on: ${{ matrix.os }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true
          cache-dependency-path: go.sum
      - uses: actions/setup-node@v4
        with:
          node-version: 24
          cache: npm
          cache-dependency-path: frontend/package-lock.json
      - name: Install Linux build dependencies (GTK/WebKit for Wails)
        if: runner.os == 'Linux'
        run: |
          sudo apt-get install -y --no-install-recommends libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config \
            || (sudo apt-get update && sudo apt-get install -y --no-install-recommends libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config)
      - name: Cache Wails CLI
        id: wails-cache
        uses: actions/cache@v4
        with:
          path: ~/go/bin
          key: wails-v2.17.4-${{ runner.os }}-${{ runner.arch }}
      - name: Install Wails CLI (pinned to go.mod version)
        if: steps.wails-cache.outputs.cache-hit != 'true'
        shell: bash
        run: go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4
      - name: Add Go bin to PATH
        shell: bash
        run: echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"
      - name: Cache appimagetool
        if: runner.os == 'Linux'
        uses: actions/cache@v4
        with:
          path: build/appimage/appimagetool-x86_64.AppImage
          key: appimagetool-continuous-x86_64
      - name: Build and package installer
        shell: bash
        env:
          MACOS_CERT_P12_BASE64: ${{ secrets.MACOS_CERT_P12_BASE64 }}
          MACOS_CERT_PASSWORD: ${{ secrets.MACOS_CERT_PASSWORD }}
          MACOS_SIGN_IDENTITY: ${{ secrets.MACOS_SIGN_IDENTITY }}
          APPLE_API_KEY_BASE64: ${{ secrets.APPLE_API_KEY_BASE64 }}
          APPLE_API_KEY_ID: ${{ secrets.APPLE_API_KEY_ID }}
          APPLE_API_ISSUER_ID: ${{ secrets.APPLE_API_ISSUER_ID }}
          WINDOWS_CERT_PFX_BASE64: ${{ secrets.WINDOWS_CERT_PFX_BASE64 }}
          WINDOWS_CERT_PASSWORD: ${{ secrets.WINDOWS_CERT_PASSWORD }}
        run: bash scripts/package.sh ${{ matrix.platform }}
      - name: Upload artifact
        uses: actions/upload-artifact@v4
        with:
          name: ${{ matrix.asset }}
          path: dist/${{ matrix.asset }}
          if-no-files-found: error
          compression-level: 0
          retention-days: 1

  release:
    needs: [test, build]
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          sparse-checkout: scripts
      - name: Download platform installers
        uses: actions/download-artifact@v4
        with:
          path: dist
          merge-multiple: true
      - name: Publish to Release (checksums, upload, stale-asset cleanup)
        env:
          GH_TOKEN: ${{ github.token }}
        run: bash scripts/release.sh
```
