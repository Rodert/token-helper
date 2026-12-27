#!/usr/bin/env bash
# Publish platform installers to a GitHub Release and clean up stale assets.
#
# Called by the release job in .github/workflows/build.yml after the three
# platform installers have been downloaded into dist/. Release logic lives
# here (not in the workflow) so it can change without editing the workflow
# file, which the maintainer updates manually.
#
# Behavior:
#   - push to main / manual run  -> update the rolling "dev" pre-release
#   - push of a v* tag           -> create/update that formal release
#   - after uploading, delete stale token-helper-* assets that are not part
#     of the current artifact set (e.g. old .zip/.tar.gz builds). Assets
#     without the token-helper- prefix are never touched, so files uploaded
#     by hand stay. Cleanup failures warn but do not fail the release.
set -euo pipefail

# Current artifact set: everything else named token-helper-* is stale.
KEEP=(
  "token-helper-windows-amd64-installer.exe"
  "token-helper-macos-universal.dmg"
  "token-helper-linux-amd64.AppImage"
  "SHA256SUMS.txt"
)

cd "$(dirname "$0")/.."

if [ ! -d dist ]; then
  echo "error: dist/ not found; download platform installers first" >&2
  exit 1
fi

# Checksums over the installers (not over SHA256SUMS.txt itself).
(cd dist && sha256sum token-helper-* > SHA256SUMS.txt)
ls -lh dist/

NOTES="Automated build from commit ${GITHUB_SHA:-unknown}. Downloads: Windows installer (.exe), macOS disk image (.dmg, Intel + Apple silicon), Linux AppImage (chmod +x before running; needs libgtk-3 and libwebkit2gtk-4.1). Builds are not code-signed yet: on Windows click \"More info\" then \"Run anyway\"; on macOS allow the app under System Settings > Privacy & Security."

if [ "${GITHUB_REF_TYPE:-}" = "tag" ]; then
  TAG="${GITHUB_REF_NAME:?GITHUB_REF_NAME is required for tag builds}"
  TITLE="token-helper $TAG"
  CREATE_FLAGS=()
else
  TAG="dev"
  TITLE="token-helper dev build (automated)"
  CREATE_FLAGS=(--prerelease)
fi

if ! gh release view "$TAG" >/dev/null 2>&1; then
  gh release create "$TAG" "${CREATE_FLAGS[@]}" --title "$TITLE" --notes "$NOTES"
fi

gh release upload "$TAG" dist/* --clobber
gh release edit "$TAG" --title "$TITLE" --notes "$NOTES"

# Clean up stale token-helper-* assets (old .zip/.tar.gz builds etc.).
# Keep the current artifact set; never touch other files.
echo "Cleaning up stale assets on release $TAG ..."
assets="$(gh release view "$TAG" --json assets --jq '.assets[].name' 2>/dev/null || true)"
for name in $assets; do
  keep=0
  for k in "${KEEP[@]}"; do
    if [ "$name" = "$k" ]; then
      keep=1
      break
    fi
  done
  if [ "$keep" -eq 1 ]; then
    echo "  keep: $name"
    continue
  fi
  case "$name" in
    token-helper-*)
      echo "  delete stale asset: $name"
      gh release delete-asset "$TAG" "$name" -y \
        || echo "::warning::failed to delete stale asset $name (continuing)"
      ;;
    *)
      echo "  keep (not managed by CI): $name"
      ;;
  esac
done

echo "Release $TAG published."
