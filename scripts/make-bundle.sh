#!/usr/bin/env bash
# Build a macOS .app bundle around the nativeView desktop binary so it can be
# double-clicked from Finder. A Finder launch starts with CWD="/" which would
# make the app mislocate its data dir, so the bundle executable exports
# FACEBOOK_AUTO_ROOT back at the project root before exec'ing the real binary.
#
# Inputs (all overridable via the environment; sane defaults are provided):
#   DESKTP_BIN / DESKTOP_BIN  absolute path to the built desktop binary (required)
#   APP_BUNDLE               absolute output path to the .app (required)
#   APP_ROOT                 project root baked into the bundle (default: repo root)
#   APP_DISPLAY              display name (default: "Facebook Auto")
#   APP_EXEC                 bundle executable name, no spaces (default: FacebookAuto)
#   APP_BUNDLE_ID            bundle id (default: com.merhab.facebook-auto)
#   LOGO                     source PNG for the icon (empty => no icon)
set -euo pipefail

DESKTOP_BIN="${DESKTOP_BIN:-${DESKTP_BIN:-}}"
: "${APP_BUNDLE:?APP_BUNDLE is required}"
: "${DESKTOP_BIN:?DESKTOP_BIN is required}"

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# Make a path absolute relative to the caller's CWD without GNU-Make's
# space-splitting. Make invokes this from the repo root, so relative inputs
# resolve here.
absol() {
	case "$1" in
		/*) printf '%s\n' "$1" ;;
		*)  printf '%s/%s\n' "$PWD" "$1" ;;
	esac
}

APP_ROOT="$(absol "${APP_ROOT:-$REPO_ROOT}")"
APP_BUNDLE="$(absol "$APP_BUNDLE")"
DESKTOP_BIN="$(absol "$DESKTOP_BIN")"
LOGO="$(absol "${LOGO:-}")"
APP_DISPLAY="${APP_DISPLAY:-Facebook Auto}"
APP_EXEC="${APP_EXEC:-FacebookAuto}"
APP_BUNDLE_ID="${APP_BUNDLE_ID:-com.merhab.facebook-auto}"
LOGO="${LOGO:-}"

BINBASE="$(basename "$DESKTOP_BIN")"
CONTENTS="$APP_BUNDLE/Contents"
MACOS_DIR="$CONTENTS/MacOS"
RES="$CONTENTS/Resources"

# Recreate the bundle from scratch so stale files never linger.
rm -rf "$APP_BUNDLE"
mkdir -p "$MACOS_DIR" "$RES"

# 1) Place the real desktop binary inside the bundle.
cp "$DESKTOP_BIN" "$MACOS_DIR/$BINBASE"
chmod +x "$MACOS_DIR/$BINBASE"

# 2) Wrapper executable: set FACEBOOK_AUTO_ROOT then exec the real binary.
#    $(BINBASE) expands now to the inner binary name; \$0/\$@ stay literal.
cat > "$MACOS_DIR/$APP_EXEC" <<EOF
#!/bin/sh
export FACEBOOK_AUTO_ROOT="$APP_ROOT"
HERE=\$(cd "\$(dirname "\$0")" && pwd)
exec "\$HERE/$BINBASE" "\$@"
EOF
chmod +x "$MACOS_DIR/$APP_EXEC"

# 3) Icon: build a .icns from LOGO with sips + iconutil when available.
ICON_LINE=""
if [ -n "$LOGO" ] && [ -f "$LOGO" ] && command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
	ICONSET="$(mktemp -d)/AppIcon.iconset"
	mkdir -p "$ICONSET"
	for sz in 16 32 64 128 256 512; do
		sips -z "$sz" "$sz" "$LOGO" --out "$ICONSET/icon_${sz}x${sz}.png" >/dev/null 2>&1 || true
	done
	if iconutil -c icns "$ICONSET" -o "$RES/AppIcon.icns" 2>/dev/null && [ -f "$RES/AppIcon.icns" ]; then
		ICON_LINE='  <key>CFBundleIconFile</key>
  <string>AppIcon</string>'
	fi
fi

# 4) Info.plist (CFBundleExecutable points at the wrapper).
cat > "$CONTENTS/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>${APP_DISPLAY}</string>
  <key>CFBundleDisplayName</key>
  <string>${APP_DISPLAY}</string>
  <key>CFBundleExecutable</key>
  <string>${APP_EXEC}</string>
  <key>CFBundleIdentifier</key>
  <string>${APP_BUNDLE_ID}</string>
  <key>CFBundleVersion</key>
  <string>1</string>
  <key>CFBundleShortVersionString</key>
  <string>1.0</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>11.0</string>
  <key>LSUIElement</key>
  <false/>
${ICON_LINE}
</dict>
</plist>
EOF

echo "bundle: $APP_BUNDLE (FACEBOOK_AUTO_ROOT=$APP_ROOT)"
