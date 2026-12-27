# CI 自动打包与发布（已启用）

`.github/workflows/build.yml` 已由维护者手动添加到仓库（提交 `89aff31`，推送通道无 workflows 权限，故走手动添加）。
本文嵌入的 YAML 与仓库内文件**逐字一致**，供对照；要改 CI 时两处同步修改（workflow 文件仍需维护者手动提交）。

## 触发与发布规则（2026-12-27 定版）

| 触发 | 做什么 | 产物去哪 |
|---|---|---|
| push 到 `main` | 跑单测 → 打包三平台 | 更新 Release 里的 **`dev` 滚动预发布**（覆盖旧产物，不新建） |
| push `v*` tag（如 `v0.3.0`） | 跑单测 → 打包三平台 | 新建对应**正式版 Release** |
| Actions 页面手动触发 | 同上 | `dev` 预发布（在 tag 上手动则发正式版） |

- 三平台产物：`token-helper-windows-amd64.zip`、`token-helper-macos-universal.zip`（Intel + Apple 芯片通用一个包）、`token-helper-linux-amd64.tar.gz`，附 `SHA256SUMS.txt` 校验文件。
- 测试 job 先跑：前端构建 + `go vet` + `go test`（Linux 带 `webkit2_41` tag 并装 GTK/WebKit 依赖），失败不打包。
- Linux 构建：ubuntu-latest + `libgtk-3-dev libwebkit2gtk-4.1-dev` + `-tags webkit2_41`（Ubuntu 24.04 起 WebKitGTK 只有 4.1 API）。
- Go 版本走 `go-version-file: go.mod`，Wails CLI 锁定 `v2.17.4` 与 go.mod 一致，Node 24。
- 签名后置：签名步骤占位，secrets 未配置自动跳过、未签名照常发布；macOS 已有 Apple Developer Program 会员，配好 secrets 即自动签名+公证；Windows 倾向 Certum 3 年期云签名 OV，购买后填 secrets。
- Linux 运行依赖（Ubuntu 24.04）：`sudo apt install libgtk-3-0t64 libwebkit2gtk-4.1-0`。

## 首次验证

1. 打开仓库 **Actions** 页，确认 `build` workflow 已出现；手动 **Run workflow** 跑一次（或随便 push 一次 main）。
2. 三个 job 顺序变绿：`test` → `build`（三平台矩阵）→ `release`。
3. 打开仓库 **Releases**，应看到 `dev` 预发布，内含三平台包 + `SHA256SUMS.txt`。
4. 发正式版：打 tag 推送，如 `git tag v0.3.0 && git push origin v0.3.0`，等 Actions 跑完，Releases 里出现 `v0.3.0` 正式版。
5. 任一平台 job 失败：点进日志看失败步骤；测试失败不会打包、不会更新 Release，这是预期保护。

## workflow 原文（与 `.github/workflows/build.yml` 一致）

```yaml
name: build

# 每次 push 到 main：跑单测 -> 打包 Windows / macOS universal / Linux -> 更新 Release 里的 dev 预发布产物
# push v* tag（如 v1.0.0）：同样打包，产物进对应正式版 Release
# 也可以在 Actions 页面手动触发（workflow_dispatch），产物进 dev 预发布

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
      - name: 安装 Linux 构建依赖（Wails 需要 GTK/WebKit）
        run: |
          sudo apt-get update
          sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config
      - name: 前端构建（tsc + vite）
        working-directory: frontend
        run: |
          npm ci
          npm run build
      - name: Go vet 与单测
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
            extra: ""
            asset: token-helper-windows-amd64.zip
          - os: macos-latest
            platform: darwin/universal
            extra: ""
            asset: token-helper-macos-universal.zip
          - os: ubuntu-latest
            platform: linux/amd64
            extra: "-tags webkit2_41"
            asset: token-helper-linux-amd64.tar.gz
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
      - name: 安装 Linux 构建依赖（Wails 需要 GTK/WebKit）
        if: runner.os == 'Linux'
        run: |
          sudo apt-get update
          sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config
      - name: 安装 Wails CLI（版本与 go.mod 对齐）
        shell: bash
        run: |
          go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4
          echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"
      - name: 构建桌面应用
        shell: bash
        run: wails build -platform ${{ matrix.platform }} ${{ matrix.extra }} -clean

      # ---- 签名占位：secrets 未配置时跳过，未签名产物照常发布 ----
      - name: macOS 签名与公证（配好 secrets 后自动执行）
        if: runner.os == 'macOS'
        env:
          MACOS_CERT_P12_BASE64: ${{ secrets.MACOS_CERT_P12_BASE64 }}
          MACOS_CERT_PASSWORD: ${{ secrets.MACOS_CERT_PASSWORD }}
          MACOS_SIGN_IDENTITY: ${{ secrets.MACOS_SIGN_IDENTITY }}
          APPLE_API_KEY_BASE64: ${{ secrets.APPLE_API_KEY_BASE64 }}
          APPLE_API_KEY_ID: ${{ secrets.APPLE_API_KEY_ID }}
          APPLE_API_ISSUER_ID: ${{ secrets.APPLE_API_ISSUER_ID }}
        run: |
          if [ -z "$MACOS_CERT_P12_BASE64" ]; then
            echo "未配置 macOS 签名 secrets，跳过签名（未签名产物）"
            exit 0
          fi
          APP=$(find build/bin -maxdepth 1 -name '*.app' | head -1)
          echo "$MACOS_CERT_P12_BASE64" | base64 --decode > /tmp/cert.p12
          security create-keychain -p ci build.keychain
          security default-keychain -s build.keychain
          security unlock-keychain -p ci build.keychain
          security import /tmp/cert.p12 -k build.keychain -P "$MACOS_CERT_PASSWORD" -T /usr/bin/codesign
          security set-key-partition-list -S apple-tool:,apple: -s -k ci build.keychain
          codesign --deep --force --options runtime --sign "$MACOS_SIGN_IDENTITY" "$APP"
          if [ -n "$APPLE_API_KEY_BASE64" ]; then
            echo "$APPLE_API_KEY_BASE64" | base64 --decode > /tmp/api-key.p8
            ditto -c -k --keepParent "$APP" /tmp/app.zip
            xcrun notarytool submit /tmp/app.zip --key /tmp/api-key.p8 \
              --key-id "$APPLE_API_KEY_ID" --issuer "$APPLE_API_ISSUER_ID" --wait
            xcrun stapler staple "$APP"
          fi
      - name: Windows 签名（配好 secrets 后自动执行）
        if: runner.os == 'Windows'
        shell: pwsh
        env:
          WINDOWS_CERT_PFX_BASE64: ${{ secrets.WINDOWS_CERT_PFX_BASE64 }}
          WINDOWS_CERT_PASSWORD: ${{ secrets.WINDOWS_CERT_PASSWORD }}
        run: |
          if (-not $env:WINDOWS_CERT_PFX_BASE64) {
            Write-Host "未配置 Windows 签名 secrets，跳过签名（未签名产物）"
            exit 0
          }
          [IO.File]::WriteAllBytes("cert.pfx", [Convert]::FromBase64String($env:WINDOWS_CERT_PFX_BASE64))
          $exe = Get-ChildItem build/bin -Filter *.exe | Select-Object -First 1
          & signtool sign /f cert.pfx /p $env:WINDOWS_CERT_PASSWORD /fd SHA256 `
            /tr http://timestamp.digicert.com /td SHA256 $exe.FullName
          # Certum 云签名：购买后按其文档改用云签名工具命令，secrets 命名可沿用

      - name: 打包产物
        shell: bash
        run: |
          mkdir -p dist
          case "$RUNNER_OS" in
            Windows)
              (cd build/bin && 7z a "../../dist/${{ matrix.asset }}" token-helper.exe)
              ;;
            macOS)
              ditto -c -k --keepParent build/bin/token-helper.app "dist/${{ matrix.asset }}"
              ;;
            Linux)
              tar -czf "dist/${{ matrix.asset }}" -C build/bin token-helper
              ;;
          esac
          ls -lh dist/
      - name: 上传产物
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
      - name: 下载三平台产物
        uses: actions/download-artifact@v4
        with:
          path: dist
          merge-multiple: true
      - name: 生成校验文件
        run: |
          cd dist
          sha256sum token-helper-* > SHA256SUMS.txt
          ls -lh
      - name: 发布到 Release
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          NOTES="自动构建，提交 $GITHUB_SHA。未签名包：Windows 首次运行点「更多信息 -> 仍要运行」，macOS 在「系统设置 -> 隐私与安全性」放行（或终端执行 xattr -cr /Applications/token-helper.app）。"
          if [ "$GITHUB_REF_TYPE" = "tag" ]; then
            TAG="$GITHUB_REF_NAME"
            gh release view "$TAG" >/dev/null 2>&1 || \
              gh release create "$TAG" --title "token-helper $TAG" --notes "$NOTES"
            gh release upload "$TAG" dist/* --clobber
          else
            gh release view dev >/dev/null 2>&1 || \
              gh release create dev --prerelease --title "token-helper 开发版（自动构建）" --notes "$NOTES"
            gh release upload dev dist/* --clobber
            gh release edit dev --notes "$NOTES"
          fi
```
