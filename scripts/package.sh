#!/usr/bin/env bash
# token-helper 三平台打包脚本：构建 + 签名占位 + 安装包产物到 dist/
# 用法：bash scripts/package.sh <windows/amd64|darwin/universal|linux/amd64>
# CI workflow 只调用本脚本；改打包逻辑改这里，不用改 workflow。
# 签名 secrets 通过环境变量传入，未配置自动跳过、未签名照常出包。
set -euo pipefail
cd "$(dirname "$0")/.."
PLATFORM="${1:?usage: package.sh <windows/amd64|darwin/universal|linux/amd64>}"
mkdir -p dist
# 构建提速/瘦身：-m 跳过 go mod tidy、-nosyncgomod 不改 go.mod（均已提交锁定）；
# -skipbindings 跳过绑定生成（前端走 window.go.main.App，不 import wailsjs）；
# -trimpath + -ldflags "-s -w" 去路径与符号表，减小体积、加快上传。
WAILS_BUILD=(wails build -m -nosyncgomod -skipbindings -trimpath -ldflags "-s -w")
# 应用图标：仓库不存二进制，缺失时从内嵌 base64 生成（Wails/AppImage 用）
if [ ! -f build/appicon.png ]; then
  echo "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" | base64 --decode > build/appicon.png
fi

case "$PLATFORM" in
windows/amd64)
  # NSIS 安装包：GitHub windows runner 预装 NSIS 但不在 PATH，先查预装路径，
  # 找不到才 choco install（慢，约 1 分钟）。
  if ! command -v makensis >/dev/null 2>&1; then
    for d in "/c/Program Files (x86)/NSIS" "/c/Program Files/NSIS"; do
      if [ -x "$d/makensis.exe" ]; then export PATH="$PATH:$d"; break; fi
    done
  fi
  if ! command -v makensis >/dev/null 2>&1; then
    choco install nsis -y --no-progress
    export PATH="$PATH:/c/Program Files (x86)/NSIS:/c/Program Files/NSIS"
  fi
  "${WAILS_BUILD[@]}" -platform windows/amd64 -nsis
  INSTALLER=$(ls build/bin/*-installer.exe | head -1)
  cp "$INSTALLER" dist/token-helper-windows-amd64-installer.exe
  # 签名占位：签安装包 exe，secrets 未配置跳过
  if [ -n "${WINDOWS_CERT_PFX_BASE64:-}" ]; then
    echo "$WINDOWS_CERT_PFX_BASE64" | base64 --decode > cert.pfx
    # signtool 随 Windows SDK 提供，路径因 runner 镜像而异，动态查找
    SIGNTOOL=$(ls "/c/Program Files (x86)/Windows Kits/10/bin/"*/x64/signtool.exe 2>/dev/null | tail -1)
    "$SIGNTOOL" sign //f cert.pfx //p "$WINDOWS_CERT_PASSWORD" //fd SHA256 \
      //tr http://timestamp.digicert.com //td SHA256 dist/token-helper-windows-amd64-installer.exe
    rm -f cert.pfx
    # Certum 云签名：购买后按其文档改用云签名工具命令，secrets 命名沿用
  else
    echo "未配置 Windows 签名 secrets，跳过签名（未签名安装包）"
  fi
  ;;

darwin/universal)
  "${WAILS_BUILD[@]}" -platform darwin/universal
  APP=$(find build/bin -maxdepth 1 -name '*.app' | head -1)
  # 签名+公证占位：secrets 未配置跳过
  if [ -n "${MACOS_CERT_P12_BASE64:-}" ]; then
    echo "$MACOS_CERT_P12_BASE64" | base64 --decode > /tmp/cert.p12
    security create-keychain -p ci build.keychain
    security default-keychain -s build.keychain
    security unlock-keychain -p ci build.keychain
    security import /tmp/cert.p12 -k build.keychain -P "$MACOS_CERT_PASSWORD" -T /usr/bin/codesign
    security set-key-partition-list -S apple-tool:,apple: -s -k ci build.keychain
    codesign --deep --force --options runtime --sign "$MACOS_SIGN_IDENTITY" "$APP"
    if [ -n "${APPLE_API_KEY_BASE64:-}" ]; then
      echo "$APPLE_API_KEY_BASE64" | base64 --decode > /tmp/api-key.p8
      ditto -c -k --keepParent "$APP" /tmp/app.zip
      xcrun notarytool submit /tmp/app.zip --key /tmp/api-key.p8 \
        --key-id "$APPLE_API_KEY_ID" --issuer "$APPLE_API_ISSUER_ID" --wait
      xcrun stapler staple "$APP"
    fi
  else
    echo "未配置 macOS 签名 secrets，跳过签名（未签名产物）"
  fi
  # DMG：.app + Applications 快捷方式
  STAGING=$(mktemp -d)
  cp -R "$APP" "$STAGING/"
  ln -s /Applications "$STAGING/Applications"
  hdiutil create -volname "token-helper" -srcfolder "$STAGING" -ov -format UDZO \
    dist/token-helper-macos-universal.dmg
  rm -rf "$STAGING"
  ;;

linux/amd64)
  "${WAILS_BUILD[@]}" -platform linux/amd64 -tags webkit2_41
  APPDIR=build/appimage/token-helper.AppDir
  rm -rf "$APPDIR"
  mkdir -p "$APPDIR/usr/bin"
  cp build/bin/token-helper "$APPDIR/usr/bin/token-helper"
  cp build/appicon.png "$APPDIR/token-helper.png"
  cat > "$APPDIR/token-helper.desktop" <<'DESKTOP'
[Desktop Entry]
Type=Application
Name=token-helper
Comment=One-click API key setup for AI coding tools
Exec=token-helper
Icon=token-helper
Categories=Development;Utility;
Terminal=false
DESKTOP
  cat > "$APPDIR/AppRun" <<'APPRUN'
#!/bin/sh
HERE="$(dirname "$(readlink -f "$0")")"
exec "$HERE/usr/bin/token-helper" "$@"
APPRUN
  chmod +x "$APPDIR/AppRun" "$APPDIR/usr/bin/token-helper"
  # appimagetool：--appimage-extract-and-run 免 FUSE
  TOOL=build/appimage/appimagetool-x86_64.AppImage
  if [ ! -f "$TOOL" ]; then
    curl -fsSL -o "$TOOL" \
      https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-x86_64.AppImage
    chmod +x "$TOOL"
  fi
  chmod -R a+rX "$APPDIR"
  ARCH=x86_64 "$TOOL" --appimage-extract-and-run "$APPDIR" \
    dist/token-helper-linux-amd64.AppImage
  ;;

*)
  echo "unknown platform: $PLATFORM" >&2
  exit 1
  ;;
esac

ls -lh dist/
