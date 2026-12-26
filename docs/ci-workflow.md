# CI 构建 workflow（需手动添加）

当前推送通道（GitHub App）没有 workflows 权限，无法直接推送 `.github/workflows/*`。
请维护者在 GitHub 网页或本地 git 中把下面内容保存为 **`.github/workflows/build.yml`** 并提交一次，
之后每次 push / PR 会自动跑测试并构建 Windows / macOS 产物（作为 Actions artifact 下载）。

```yaml
name: build

on:
  push:
    branches: [main]
  pull_request:
  workflow_dispatch:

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
      - name: 前端构建（tsc + vite）
        working-directory: frontend
        run: |
          npm install
          npm run build
      - name: Go 测试与 vet
        run: |
          go vet ./...
          go test ./...

  build:
    needs: test
    strategy:
      fail-fast: false
      matrix:
        include:
          - os: windows-latest
            platform: windows/amd64
            artifact: token-helper-windows-amd64
          - os: macos-latest
            platform: darwin/arm64
            artifact: token-helper-macos-arm64
          - os: macos-13
            platform: darwin/amd64
            artifact: token-helper-macos-amd64
    runs-on: ${{ matrix.os }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
      - uses: actions/setup-node@v4
        with:
          node-version: 24
      - name: 安装 Wails CLI
        run: go install github.com/wailsapp/wails/v2/cmd/wails@latest
      - name: 构建桌面应用
        run: wails build -platform ${{ matrix.platform }} -clean
      - name: 上传产物
        uses: actions/upload-artifact@v4
        with:
          name: ${{ matrix.artifact }}
          path: build/bin/
          if-no-files-found: error
```

说明：

- 产物未做代码签名/公证：Windows 首次运行可能有 SmartScreen 提示，macOS 需右键打开或清除隔离标记；签名与自动更新在第二期。
- `go-version-file: go.mod` 保证 CI 与本地 Go 版本一致。
