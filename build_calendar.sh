#!/bin/sh
# Build locally. No permission prompt, Apple account, or network required.
set -eu
umask 077
cd "$(dirname "$0")"
base="$HOME/Library/Application Support/KindleDesk"
name="Kindle Desk Calendar.app"
mkdir -p "$base"
stage=$(mktemp -d "$base/.build.XXXXXX")
trap 'rm -rf "$stage"' EXIT
app="$stage/$name"
mkdir -p "$app/Contents/MacOS"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleIdentifier</key><string>local.kindledesk.calendar</string>
    <key>CFBundleName</key><string>Kindle Desk Calendar</string>
    <key>CFBundlePackageType</key><string>APPL</string>
    <key>CFBundleExecutable</key><string>KindleDeskCalendar</string>
    <key>CFBundleVersion</key><string>1</string>
    <key>LSMinimumSystemVersion</key><string>14.0</string>
    <key>LSUIElement</key><true/>
    <key>NSCalendarsFullAccessUsageDescription</key>
    <string>Kindle Desk reads Calendar events to show busy times on your desk display. It does not change events or share titles.</string>
</dict>
</plist>
PLIST
/usr/bin/plutil -lint "$app/Contents/Info.plist"
/usr/bin/swiftc -O agenda.swift -o "$app/Contents/MacOS/KindleDeskCalendar"
/usr/bin/codesign --force --sign - --timestamp=none "$app"
/usr/bin/codesign --verify --strict "$app"
if [ -e "$base/$name" ]; then
    if [ "$(/usr/bin/plutil -extract CFBundleIdentifier raw "$base/$name/Contents/Info.plist")" != local.kindledesk.calendar ]; then
        echo "Unexpected application at destination. Leaving it untouched." >&2
        exit 1
    fi
    mv "$base/$name" "$stage/previous.app"
fi
if ! mv "$app" "$base/$name"; then
    if [ -d "$stage/previous.app" ]; then mv "$stage/previous.app" "$base/$name"; fi
    exit 1
fi
echo "Installed $base/$name"
