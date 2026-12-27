# CI 自动打包与发布（已启用）

`.github/workflows/build.yml` 已由维护者手动添加到仓库（提交 `89aff31`，推送通道无 workflows 权限，故走手动添加）。
本文嵌入的 YAML 与仓库内文件**逐字一致**，供对照；要改 CI 时两处同步修改（workflow 文件仍需维护者手动提交）。
打包逻辑在仓库脚本 `scripts/package.sh` 里，workflow 只调用它——以后改打包方式只改脚本，不用再动 workflow。

## 触发与发布规则（2026-12-27 定版）

| 触发 | 做什么 | 产物去哪 |
|---|---|---|
| push 到 `main` | 跑单测 → 打包三平台安装包 | 更新 Release 里的 **`dev` 滚动预发布**（覆盖旧产物，不新建） |
| push `v*` tag（如 `v0.3.0`） | 跑单测 → 打包三平台安装包 | 新建对应**正式版 Release** |
| Actions 页面手动触发 | 同上 | `dev` 预发布（在 tag 上手动则发正式版） |

- 三平台安装包：`token-helper-windows-amd64-installer.exe`（NSIS 安装程序，注册 `token-helper://` 协议）、`token-helper-macos-universal.dmg`（Intel + Apple 芯片通用，内含 .app 与 Applications 快捷方式）、`token-helper-linux-amd64.AppImage`，附 `SHA256SUMS.txt` 校验文件。
- Release 标题与说明为英文（对外文案英文规则）。
- 测试 job 先跑：前端构建 + `go vet` + `go test`（Linux 带 `webkit2_41` tag 并装 GTK/WebKit 依赖），失败不打包。
- Linux 构建：ubuntu-latest + `libgtk-3-dev libwebkit2gtk-4.1-dev` + `-tags webkit2_41`（Ubuntu 24.04 起 WebKitGTK 只有 4.1 API）；AppImage 用 appimagetool `--appimage-extract-and-run` 打包（免 FUSE）。
- Go 版本走 `go-version-file: go.mod`，Wails CLI 锁定 `v2.17.4` 与 go.mod 一致，Node 24。
- 签名后置：签名步骤在 `scripts/package.sh` 里占位（Windows 签安装包 exe、macOS 签 .app 后打 DMG），secrets 未配置自动跳过、未签名照常发布；macOS 已有 Apple Developer Program 会员，配好 secrets 即自动签名+公证；Windows 倾向 Certum 3 年期云签名 OV，购买后填 secrets。
- Linux 运行依赖（Ubuntu 24.04）：`sudo apt install libgtk-3-0t64 libwebkit2gtk-4.1-0`，AppImage 需 `chmod +x` 后运行。

## 首次验证

1. 打开仓库 **Actions** 页，确认 `build` workflow 已出现；手动 **Run workflow** 跑一次（或随便 push 一次 main）。
2. 三个 job 顺序变绿：`test` → `build`（三平台矩阵）→ `release`。
3. 打开仓库 **Releases**，应看到 `dev` 预发布，内含三平台安装包 + `SHA256SUMS.txt`。
4. 发正式版：打 tag 推送，如 `git tag v0.3.0 && git push origin v0.3.0`，等 Actions 跑完，Releases 里出现 `v0.3.0` 正式版。
5. 任一平台 job 失败：点进日志看失败步骤；测试失败不会打包、不会更新 Release，这是预期保护。

## workflow 原文（与 `.github/workflows/build.yml` 一致）

```yaml
name: build

# Every push to main: run tests -> build Windows / macOS universal / Linux installers -> update the dev pre-release
# Pushing a v* tag (e.g. v1.0.0): same build, artifacts go to that formal release
# Can also be triggered manually from the Actions tab (workflow_dispatch)
# Packaging logic lives in scripts/package.sh; this workflow only calls it.

on:
  push:
    branches: [main]
    tags: ["v*"]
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
      - uses: actions/setup-node@v4
        with:
          node-version: 24
          cache: npm
          cache-dependency-path: frontend/package-lock.json
      - name: Install Linux build dependencies (GTK/WebKit for Wails)
        run: |
          sudo apt-get update
          sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config
      - name: Frontend build (tsc + vite)
        working-directory: frontend
        run: |
          npm ci
          npm run build
      - name: Go vet and unit tests
        run: |
          go vet -tags webkit2_41 ./...
          go test -tags webkit2_41 ./...

  build:
    needs: test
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
      - uses: actions/setup-node@v4
        with:
          node-version: 24
          cache: npm
          cache-dependency-path: frontend/package-lock.json
      - name: Install Linux build dependencies (GTK/WebKit for Wails)
        if: runner.os == 'Linux'
        run: |
          sudo apt-get update
          sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config
      - name: Install Wails CLI (pinned to go.mod version)
        shell: bash
        run: |
          go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4
          echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"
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

  release:
    needs: build
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: Download platform installers
        uses: actions/download-artifact@v4
        with:
          path: dist
          merge-multiple: true
      - name: Generate checksums
        run: |
          cd dist
          sha256sum token-helper-* > SHA256SUMS.txt
          ls -lh
      - name: Publish to Release
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          NOTES="Automated build from commit $GITHUB_SHA. Downloads: Windows installer (.exe), macOS disk image (.dmg, Intel + Apple silicon), Linux AppImage (chmod +x before running; needs libgtk-3 and libwebkit2gtk-4.1). Builds are not code-signed yet: on Windows click \"More info\" then \"Run anyway\"; on macOS allow the app under System Settings > Privacy & Security."
          if [ "$GITHUB_REF_TYPE" = "tag" ]; then
            TAG="$GITHUB_REF_NAME"
            gh release view "$TAG" >/dev/null 2>&1 || \
              gh release create "$TAG" --title "token-helper $TAG" --notes "$NOTES"
            gh release upload "$TAG" dist/* --clobber
            gh release edit "$TAG" --notes "$NOTES"
          else
            gh release view dev >/dev/null 2>&1 || \
              gh release create dev --prerelease --title "token-helper dev build (automated)" --notes "$NOTES"
            gh release upload dev dist/* --clobber
            gh release edit dev --title "token-helper dev build (automated)" --notes "$NOTES"
          fi
```
