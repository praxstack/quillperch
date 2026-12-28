package main

// Only these fixed sh programs cross SSH. Home stays in front while the
// unregistered desk window runs. A process name alone never identifies it.
const readerChecks = `
power() { lipc-get-prop com.lab126.powerd "$1"; }
front() { lipc-get-prop com.lab126.appmgrd activeApp; }
desk() {
    case "$(readlink "$1/exe")" in
        /mnt/us/pixel-offline/"${2:-reader}"|/tmp/pixel-run.??????/pixel-offline/"${2:-reader}"|/var/tmp/pixel-run.??????/pixel-offline/"${2:-reader}") return 0;;
        *) return 1;;
    esac
}
# A process that is exiting keeps its name but has no program any more.
gone() { [ -z "$(readlink "$1/exe")" ]; }
scan() {
    reader=
    other=
    pilot=
    for p in /proc/[0-9]*; do
        [ -r "$p/status" ] && read -r key name < "$p/status" || continue
        case "$name" in
            reader) if desk "$p"; then reader=$p; elif ! gone "$p"; then other=1; fi;;
            pilot) if desk "$p" pilot; then pilot=$p; fi;;
        esac
    done
}
children() {
    for p in /proc/[0-9]*; do
        [ -r "$p/status" ] && read -r key name < "$p/status" || continue
        [ "$name" = pilot ] || continue
        parent=$(awk '/^PPid:/ {print $2}' "$p/status")
        [ "$parent" = "${1##*/}" ] && echo "$p"
    done
}
allowed() {
    [ "$(power state)" = active ] || exit 10
    # Never cover or capture a book that took the place of Home.
    [ "$(front)" = com.lab126.KPPMainApp ] || exit 11
}
scan
`

const readerStatus = readerChecks + `
awake=$(power state) || exit 1
app=$(front) || exit 1
open=0
[ -n "$reader" ] && open=1
paired=0
if [ -f /var/local/pixel-companion/peer.pem ]; then
    paired=1
    [ ! -e /var/local/pixel-companion/.new-pairing ] || paired=pending
fi
printf '%s\n' "$awake" "$app" "$open" "$(power battLevel)" "$paired"
if [ "$open" = 1 ]; then
    wget -q -T 2 -O - http://127.0.0.1:8788/v2/health 2>/dev/null || :
fi
printf '\n'
report=/mnt/us/pixel-versions/status
if [ -f "$report" ] && [ ! -L "$report" ]; then
    dd if="$report" bs=1024 count=1 2>/dev/null || :
fi
`

// The Kindle's own power controls. Waking shows the passcode screen if one is
// set; nothing here gets past it.
const wakeReader = readerChecks + `
[ "$(power state)" = active ] && exit 0
lipc-set-prop com.lab126.powerd wakeUp 1 || exit 18
i=0
while [ "$i" -lt 10 ]; do
    [ "$(power state)" = active ] && exit 0
    sleep 1
    i=$((i+1))
done
exit 18
`

const sleepReader = readerChecks + `
[ -z "$reader" ] || exit 16
# An unreadable state is not proof of sleep.
asleep() { state=$(power state) && [ -n "$state" ] || exit 17; [ "$state" != active ]; }
asleep && exit 0
lipc-set-prop com.lab126.powerd powerButton 1 || exit 17
i=0
while [ "$i" -lt 10 ]; do
    asleep && exit 0
    sleep 1
    i=$((i+1))
done
exit 17
`

const openChecks = readerChecks + `
tick() {
    read -r up rest < /proc/uptime || exit 13
    now=${up%%.*}
}
[ "$(power state)" = active ] || exit 10
[ -z "$other" ] || exit 15
`

const homeReader = openChecks + `
if [ "$(front)" != com.lab126.KPPMainApp ]; then
    tick
    homeBy=$((now+6))
    lipc-set-prop com.lab126.appmgrd start app://com.lab126.KPPMainApp || exit 11
    while [ "$(front)" != com.lab126.KPPMainApp ]; do
        tick
        [ "$now" -lt "$homeBy" ] || exit 11
        sleep 1
    done
    scan
fi
` + launchReader

const openReader = openChecks + launchReader

const launchReader = `
healthy() {
    wget -q -T 2 -O - http://127.0.0.1:8788/v2/health 2>/dev/null | grep -Eq '"(ready|first)": *true' || return 1
    tick
    [ "$now" -le "$readyBy" ]
}
settle() {
    tick
    readyBy=$((now+30))
    closeBy=
    while [ -z "$other" ] && [ -n "$reader" ]; do
        if [ -n "$(children "$reader")" ]; then
            if healthy; then allowed; exit 0; fi
            tick
            [ "$now" -lt "$readyBy" ] || exit 13
        else
            # Allow the failure notice and window to close after a crash.
            if [ -z "$closeBy" ]; then
                # Older launchers on storage show a 20 second notice.
                case "$(readlink "$reader/exe")" in
                    /mnt/us/*) closeBy=$((now+26));;
                    *) closeBy=$((now+15));;
                esac
            fi
            [ "$now" -lt "$closeBy" ] || exit 15
        fi
        sleep 1
        scan
        tick
    done
    [ -z "$other" ] || exit 15
}
ready() {
    # Legacy readers signal readiness by taking the override. A low
    # battery or an existing override needs confirmation from the page.
    if [ "$(readlink "$reader/exe")" = /mnt/us/pixel-offline/reader ] &&
       [ "$held" = 0 ] && [ "$(power preventScreenSaver)" = 1 ]; then return 0; fi
    healthy
}
allowed
settle
allowed
held=$(power preventScreenSaver)
scan
[ -z "$reader$other" ] || exit 15
tick
readyBy=$((now+30))
allowed
sh /mnt/us/documents/OfflineDesk.sh || exit 13
while [ "$now" -lt "$readyBy" ]; do
    sleep 1
    scan
    [ -z "$other" ] || exit 15
    if [ -n "$reader" ] && ready; then allowed; exit 0; fi
    tick
done
exit 13
`

// Save the pilot PIDs before TERM, while their parentage is still visible.
// Include the display watchdog, which is itself a child of pilot.
const closeReader = readerChecks + `
waitfor=
if [ -n "$reader" ]; then
    waitfor=$reader
    for child in $(children "$reader"); do
        waitfor="$waitfor $child $(children "$child")"
    done
    desk "$reader" && kill -TERM "${reader##*/}" || exit 12
fi
i=0
while :; do
    running=
    for p in $waitfor; do [ ! -d "$p" ] || running=1; done
    # The desk leaves its marker until it has given the sleep setting back.
    # Without one, any override left belongs to something else.
    if [ -z "$running" ]; then
        # An unreadable setting proves nothing, so ask again.
        held=$(power preventScreenSaver)
        [ "$held" = 0 ] && exit 0
        [ "$held" = 1 ] && [ ! -e /mnt/us/pixel-offline/desk/display.pending ] && [ ! -e /mnt/us/pixel-data/desk/display.pending ] && exit 0
    fi
    [ "$i" -lt 30 ] || exit 12
    sleep 1
    i=$((i+1))
done
`

const readScreen = readerChecks + `
allowed
fb=/sys/class/graphics/fb0
size=$(cat "$fb/virtual_size") || exit 14
stride=$(cat "$fb/stride") || exit 14
depth=$(cat "$fb/bits_per_pixel") || exit 14
[ "$depth" = 8 ] || exit 14
case "$stride" in *[!0-9]*|*[13579]) exit 14;; esac
[ "$stride" -ge 600 ] && [ "$stride" -le 1024 ] || exit 14
# Some drivers report padded or multiple pages in virtual_size. Only use
# the first page when a mode and the offset confirm it. This panel leaves
# mode empty and lists its sizes in modes.
if [ "$size" != 600,800 ]; then
    case "$(cat "$fb/mode" "$fb/modes" 2>/dev/null)" in *:600x800[pia]-*) ;; *) exit 14;; esac
    [ "$(cat "$fb/pan")" = 0,0 ] || exit 14
    [ "${size%,*}" -ge 600 ] && [ "${size%,*}" -le "$stride" ] && [ "${size#*,}" -ge 800 ] || exit 14
    size=600,800
fi
printf '%s %s %s\n' "$size" "$stride" "$depth"
dd if=/dev/fb0 bs="$stride" count=800 2>/dev/null || exit 1
allowed
`
