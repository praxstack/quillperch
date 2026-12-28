#!/bin/sh
# Name: Old desk (needs Mac)
# Author: Quillperch
dir=/mnt/us/pixel-desk
if [ "$1" != --run ]; then
    setsid sh "$0" --run </dev/null >/tmp/pixel-desk.log 2>&1 &
    exit 0
fi
exec 9>/tmp/pixel-desk.lock
flock -n 9 || exit 1
cd "$dir" || exit 1
./panel check || exit 1
base=$(cat server)
case "$base" in http://*) ;; *) exit 1 ;; esac
key=$(tr -d '-' </proc/sys/kernel/random/uuid)
[ "${#key}" = 32 ] || exit 1
power=com.lab126.powerd
owned=0
attempted=0
cleanup() {
    trap '' INT TERM HUP
    if [ "$owned" = 1 ]; then
        tries=0
        while [ "$tries" -lt 3 ]; do
            lipc-set-prop "$power" preventScreenSaver 0
            if [ "$(lipc-get-prop "$power" preventScreenSaver)" = 0 ]; then
                owned=0
                break
            fi
            tries=$((tries+1))
            sleep 1
        done
        if [ "$owned" = 1 ]; then
            echo "Could not confirm sleep restoration after 3 attempts" >&2
        fi
    fi
    if [ "$attempted" = 1 ]; then ./panel leave; fi
}
trap cleanup EXIT
trap 'exit 0' INT TERM HUP
post() {
    curl -fsS --max-time 3 -H 'X-Desk: 1' -d "$key" "$base/panel/$1"
}
sleep 2
curl -fsS --max-time 4 "$base/clock" >/dev/null || exit 1
lipc-set-prop com.lab126.appmgrd start "app://com.lab126.browser?url=$base/?panel=$key" || exit 1
attempt=0
while [ "$(post check)" != 1 ]; do
    attempt=$((attempt+1))
    [ "$attempt" -lt 15 ] || exit 1
    sleep 2
done
failures=0
while [ "$(lipc-get-prop com.lab126.appmgrd activeApp)" = com.lab126.browser ]; do
    level=$(lipc-get-prop "$power" battLevel)
    [ "$level" -gt 15 ] || break
    case "$(post check)" in
        1) failures=0 ;;
        0) break ;;
        *) failures=$((failures+1)); [ "$failures" -lt 3 ] || break; sleep 3; continue ;;
    esac
    attempted=1
    ./panel enter 2>/dev/null || break
    if [ "$owned" = 0 ] && [ "$(lipc-get-prop "$power" preventScreenSaver)" = 0 ]; then
        owned=1
        lipc-set-prop "$power" preventScreenSaver 1 || break
    fi
    sleep 5
done
