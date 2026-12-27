#!/bin/sh
set -eu
cd "$(dirname "$0")"
app="$HOME/Library/Application Support/KindleDesk/Kindle Desk Calendar.app"
test -d "$app" || ./build_calendar.sh
open -n "$app" --args --authorize
