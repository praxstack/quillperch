#!/bin/sh
# Name: Quillperch
# Author: Quillperch
umask 077
export PIXEL_USB=/mnt/us
mode=$1
# A tap runs this file under the Kindle's script launcher. The launcher stays in
# front until the file ends, and the desk opens only over Home. So a tap hands
# over to a detached copy and ends at once. The copy waits for Home to return.
if [ -z "$mode" ]; then
    # The launcher prints what this file says.
    command -v setsid >/dev/null || { echo "This Kindle cannot open Quillperch."; exit 1; }
    setsid sh "$0" --tap </dev/null >/dev/null 2>&1 &
    exit 0
fi
# Any app in front other than the departing launcher is really in use.
home() {
    waited=0
    while app=$(lipc-get-prop com.lab126.appmgrd activeApp)
        [ "$app" = tech.hackerdude.shell_integration.launcher ] && [ "$waited" -lt 75 ]; do
        usleep 200000 2>/dev/null || sleep 1
        waited=$((waited + 1))
    done
    [ "$app" = com.lab126.KPPMainApp ]
}
allowed() { home && [ "$(lipc-get-prop com.lab126.powerd state)" = active ]; }
bad() {
    case "$mode" in
        --doctor) echo '{"error":"copy"}'; exit 0;;
        -link|--check|--verify) exit 1;;
    esac
    home && eips 1 8 "${1:-Quillperch could not open. Check the free space and try again.}"
    exit 1
}

# The open file description stays locked through the detached reader.
# The kernel releases it even if the launcher is killed.
case "$mode" in
    --check|--verify|--doctor|-link) template=/tmp/pixel-tool.XXXXXX;;
    *)
        [ -d "$PIXEL_USB/pixel-offline" ] || bad "The desk folder is missing."
        exec 9>/tmp/pixel-tile.lock
        flock -n 9 2>/dev/null || exit 0
        allowed || exit 1
        eips 1 8 "Opening"
        template=/tmp/pixel-run.XXXXXX;;
esac

# Pure Go with software floating point works on hard and soft float systems.
compatible() {
    [ "$(uname -m)" = armv7l ] && [ -x /usr/bin/mesquite ] &&
        /usr/bin/lua -e 'assert(type(require("liblipclua").init) == "function")' &&
        command -v lipc-set-prop >/dev/null && command -v sha256sum >/dev/null || return 1
    fb=/sys/class/graphics/fb0
    # The driver may list both turns when the active mode is blank.
    screens="600x800 758x1024 1072x1448 1236x1648 1264x1680"
    grey="0LM 0LN 0LP 0LQ 0P1 0P2 0P6 0P7 0P8 0S1 0S2 0S3 0S4 0S7 0SA 11L 0WQ 0WP 0WN 0WM 0WL 349 346 33X 33W 3HA 3H5 3H3 3H8 3J5 3JS"
    check_screen() {
        [ "$(cat "$fb/bits_per_pixel")" = 8 ] && [ "$(cat "$fb/pan")" = 0,0 ] || return 1
        active=$(cat "$fb/mode") || return 1
        modes=$active
        [ -n "$modes" ] || modes=$(cat "$fb/modes") || return 1
        stride=$(cat "$fb/stride") || return 1
        virtual=$(cat "$fb/virtual_size") || return 1
        size=$(printf '%s\n' "$modes" | awk -v list="$screens" -v active="$active" -v row="$stride" -v area="$virtual" '
            !/^[A-Za-z]:[1-9][0-9]*x[1-9][0-9]*[pia]-[0-9]+$/ {bad=1}
            {
                split($0, a, /[:x]/)
                sub(/[pia]-.*/, "", a[3])
                if (a[2]+0 < a[3]+0) {
                    if (chosen && chosen != $0) bad=1
                    chosen=$0
                    w=a[2]
                    h=a[3]
                }
            }
            END {
                if (bad || !chosen || (active && chosen != active) ||
                    !index(" " list " ", " " w "x" h " ") ||
                    row !~ /^[1-9][0-9]*$/ || row%2 || row+0 < w+0 || row+0 > (w+0 > 1024 ? 2048 : 1024) ||
                    area !~ /^[1-9][0-9]*,[1-9][0-9]*$/) exit 1
                split(area, v, ",")
                if (v[1]+0 < w+0 || v[1]+0 > row+0 || v[2]+0 < h+0 || v[2]+0 > 65535) exit 1
                print w "," h
            }') || return 1
        # Seven inch colour and grey panels can report the same size.
        if [ "$size" = 1264,1680 ]; then
            code=$(cut -c4-6 /proc/usid) || return 1
            case " $grey " in *" $code "*) ;; *) return 1;; esac
        fi
    }
    # Versions up to 0.28 opened on this alone. An update must not lock out a
    # Kindle that they ran on, so keep the rule as it was.
    proven_screen() {
        [ "$(cat "$fb/bits_per_pixel")" = 8 ] || return 1
        [ "$(cat "$fb/virtual_size")" = 600,800 ] ||
            { grep -q ':600x800[pia]-' "$fb/mode" "$fb/modes" && [ "$(cat "$fb/pan")" = 0,0 ]; }
    }
    check_screen || proven_screen || bad "This Kindle's screen is not supported."
}
compatible || bad "This Kindle cannot open Quillperch."
[ "$1" != --check ] || exit 0

# Recreate the whole list instead of trusting paths or a truncated list.
# Only these files are copied. Ignore Finder sidecars and all saved work.
files="START-HERE.txt documents/OfflineDesk.sh pixel-offline/CLDR-LICENSE pixel-offline/Go-LICENSE
pixel-offline/LICENSE pixel-offline/XGB-LICENSE pixel-offline/app/config.xml
pixel-offline/app/index.html pixel-offline/panel pixel-offline/pilot pixel-offline/reader"
verify() (
    cd "$1" || exit 1
    # The constant list intentionally supplies one argument per path.
    # shellcheck disable=SC2086
    sha256sum $files >"$run/check" && cmp -s "$run/check" SHA256SUMS
)
# The desk runs without its leaflets. People delete or edit those.
needed="documents/OfflineDesk.sh pixel-offline/app/config.xml pixel-offline/app/index.html
pixel-offline/panel pixel-offline/pilot pixel-offline/reader"
runs() (
    cd "$1" || exit 1
    # shellcheck disable=SC2086
    sha256sum $needed >"$run/need" || exit 1
    while read -r line; do grep -qxF "$line" SHA256SUMS || exit 1; done <"$run/need"
)
check() { if [ "$files" = "$needed" ]; then runs "$1"; else verify "$1"; fi; }
# A saved version may have fewer files than this one. Its own list is safe to
# use because the folder is named after that list's hash. Allow known paths only.
listed() {
    # shellcheck disable=SC2086,SC2116
    known=" $(echo $files) "
    for name in $(cut -c67- "$1/SHA256SUMS"); do
        case "$known" in *" $name "*) echo "$name";; *) return 1;; esac
    done
}
kept() (
    case "$1" in *[!0-9a-f]*) return 1;; esac
    [ "${#1}" = 64 ] && [ -d "$versions/$1" ] && [ ! -L "$versions/$1" ] &&
        [ "$(sha256sum "$versions/$1/SHA256SUMS" | cut -d' ' -f1)" = "$1" ] &&
        files=$(listed "$versions/$1") || return 1
    for name in $files; do [ -s "$versions/$1/$name" ] || return 1; done
)
# Reading every file takes 0.8 seconds. Only read a version in full before
# using, repairing or removing it.
valid() ( kept "$1" && files=$(listed "$versions/$1") && verify "$versions/$1" )
copy() {
    mkdir -p "$2/documents" "$2/pixel-offline/app" || return 1
    for name in $files SHA256SUMS; do
        cp "$1/$name" "$2/$name" || return 1
    done
}
# /tmp may be a symlink to /var/tmp. A surviving helper can outlive
# its launcher. Keep its files even if the launcher lock has gone.
in_use() {
    real=$(readlink -f "$1") || return 0
    for link in /proc/[0-9]*/exe /proc/[0-9]*/cwd; do
        case "$(readlink "$link" 2>/dev/null)" in
            "$1"|"$1"/*|"$real"|"$real"/*) return 0;;
        esac
    done
    return 1
}
case "$mode" in
    --tap|--run)
        for dir in /tmp/pixel-run.??????; do
            [ -d "$dir" ] && [ ! -L "$dir" ] || continue
            in_use "$dir" || rm -rf "$dir"
        done;;
esac
run=$(mktemp -d "$template") || bad
stage=
trap 'rm -rf "$run"; [ -z "$stage" ] || rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
cd "$PIXEL_USB" || bad
incomplete="The copy did not finish. Copy the folder again."
versions=$PIXEL_USB/pixel-versions
from=.
whole=1
all=$files
copied=
# Checking the copy that runs also proves the files it came from.
if [ "$mode" != --verify ] && copy . "$run" 2>/dev/null && verify "$run"; then
    copied=1
elif rm -rf "$run/documents" "$run/pixel-offline" && ! verify .; then
    [ "$mode" != --verify ] || bad "$incomplete"
    whole=
    if runs .; then
        files=$needed
    else
        [ "$mode" != --doctor ] || bad "$incomplete"
        # An update stopped half way. The last version that opened is still
        # here, whole, and its list says so.
        last=$(cat "$versions/current" 2>/dev/null)
        valid "$last" || bad "$incomplete"
        from=$versions/$last
        files=$(listed "$from")
    fi
fi
[ "$1" != --verify ] || exit 0
# Never execute in the directory being updated. Use native temporary storage
# for execute bits. The system app runner must be able to read the two pages.
if [ -z "$copied" ]; then
    copy "$from" "$run" || bad
    check "$run" || bad "$incomplete"
fi
hash=$(sha256sum "$run/SHA256SUMS") || bad
hash=${hash%% *}
files=$all
cd "$run/pixel-offline" || bad
chmod 700 reader panel pilot || bad
if [ "$1" = -link ]; then
    ./pilot "$@"
    exit $?
fi
# Earlier helpers may treat every marker as a failed cleanup. Never open one
# of those over a marker, unless this version says the marker is settled.
settled() {
    { [ ! -e "$PIXEL_USB/pixel-data/desk/display.pending" ] &&
      [ ! -e "$PIXEL_USB/pixel-offline/desk/display.pending" ]; } || ./pilot -check-display
}
if [ "$from" != . ]; then
    settled || bad "$incomplete"
    eips 1 8 "Update unfinished. Using the last version."
fi
if [ "$1" = --doctor ]; then
    ./pilot -doctor || bad
    exit 0
fi
save() {
    [ ! -L "$versions/$1.new" ] && [ ! -d "$versions/$1" ] &&
        printf %s "$2" >"$versions/$1.new" && mv "$versions/$1.new" "$versions/$1"
}
snapshot() {
    target=$versions/$hash
    valid "$hash" && return 0
    stage=$(mktemp -d "$versions/new.XXXXXX") || return 1
    copy "$run" "$stage" && verify "$stage" && sync || return 1
    [ ! -L "$target" ] || return 1
    if [ ! -e "$target" ]; then
        mv "$stage" "$target" || return 1
        stage=
    else
        # Repair only package files. Publish the manifest last.
        for dir in documents pixel-offline pixel-offline/app; do
            [ ! -L "$target/$dir" ] && mkdir -p "$target/$dir" || return 1
        done
        for name in $files SHA256SUMS; do
            [ ! -d "$target/$name" ] && mv -f "$stage/$name" "$target/$name" || return 1
        done
    fi
}
# Leave the whole folder alone if it contains a link or anything extra.
remove_old() (
    [ ! -L "$versions/$1" ] && cd "$versions/$1" || return 1
    [ ! -L SHA256SUMS ] && [ -f SHA256SUMS ] && members=$(listed .) || return 1
    for dir in . documents pixel-offline pixel-offline/app; do
        [ ! -L "$dir" ] && [ -d "$dir" ] || return 1
        for path in "$dir"/* "$dir"/.[!.]* "$dir"/..?*; do
            [ ! -L "$path" ] || return 1
            [ -e "$path" ] || continue
            case "$path" in ./documents|./pixel-offline|pixel-offline/app) continue;; esac
            [ -f "$path" ] || return 1
            for name in $members SHA256SUMS; do
                [ "${path#./}" != "$name" ] || continue 2
            done
            return 1
        done
    done
    # A damaged previous version cannot replace this one.
    valid "$1" && valid "$previous" || return 1
    # A newer launch may have changed the versions during those checks.
    [ "$(cat "$versions/current")" = "$hash" ] &&
        [ "$(cat "$versions/previous")" = "$previous" ] || return 1
    # If removal stops halfway, history clears the rest on the next tap.
    cd "$versions" || return 1
    trash=$(mktemp -d "$versions/new.XXXXXX") || return 1
    mv "$1" "$trash/" && rm -rf "$trash"
)
# A stop after either save can leave an older folder without a pointer.
sweep() {
    # A lost pointer can leave the only rollback copy looking unused.
    [ "$previous" != "$hash" ] && kept "$previous" || return 0
    for dir in "$versions"/*; do
        old=${dir##*/}
        case "$old" in "$hash"|"$previous"|*[!0-9a-f]*) continue;; esac
        [ "${#old}" = 64 ] && [ -d "$dir" ] && remove_old "$old"
    done
}
# A new copy of the program ends an earlier choice to go back. A recopy changes
# the manifest time even when the zip is identical.
fresh() {
    stamp=$versions/stamp
    manifest=$PIXEL_USB/SHA256SUMS
    if [ ! -f "$stamp" ] || [ "$manifest" -nt "$stamp" ] || [ "$stamp" -nt "$manifest" ]; then
        rm -f "$versions/back" && touch -t 202001010000 "$stamp" "$manifest" || return 1
    fi
}
# Version history is optional. Never discard an old copy if a write failed.
history() {
    [ ! -L "$versions" ] && mkdir -p "$versions" || return 1
    for dir in "$versions"/new.??????; do
        [ -d "$dir" ] && [ ! -L "$dir" ] || continue
        rm -rf "$dir" || return 1
    done
    fresh || return 1
    current=$(cat "$versions/current" 2>/dev/null) || [ ! -e "$versions/current" ] || return 1
    previous=$(cat "$versions/previous" 2>/dev/null) || [ ! -e "$versions/previous" ] || return 1
    # The copy this version keeps is read in full once the desk is open.
    if [ "$current" = "$hash" ] && kept "$hash"; then later=1; return 0; fi
    # Until the new copy fits, current is still the one to go back to.
    [ "$current" = "$hash" ] || previous=$current
    snapshot || return 1
    [ "$current" != "$hash" ] || return 0
    save previous "$previous" && save current "$hash" && sweep
}
export PIXEL_PREVIOUS=
later=
previous=
if [ -n "$whole" ]; then
    history
else
    # Only a whole copy is kept as a version. A choice to go back still holds.
    if [ "$from" != . ] || { [ ! -L "$versions" ] && [ -d "$versions" ] && fresh; }; then
        previous=$(cat "$versions/current" 2>/dev/null)
        [ "$previous" != "$hash" ] || previous=$(cat "$versions/previous" 2>/dev/null)
    fi
fi
# An update stopped between its two saves can name this version twice.
[ "$previous" != "$hash" ] || previous=
if [ -n "$stage" ]; then rm -rf "$stage"; stage=; fi
back=$(cat "$versions/back" 2>/dev/null)
if [ -n "$previous" ] && [ "$back" = "$previous" ] && ! valid "$previous"; then
    rm -f "$versions/back"
    # An unfinished update matters more, and both use the same line.
    [ "$from" != . ] || eips 1 8 "The older version is damaged. Using this one."
elif kept "$previous"; then
    if [ "$back" = "$previous" ]; then
        # Let this version handle recovery when the boot is uncertain.
        if settled; then
            (files=$(listed "$versions/$previous") && copy "$versions/$previous" "$run" && verify "$run") || bad "$incomplete"
            # The run now holds the older version. Keep it out of this one's folder.
            later=
            chmod 700 reader panel pilot || bad
        fi
        PIXEL_PREVIOUS=$hash
    else
        # Choosing Go back twice returns to the current program.
        rm -f "$versions/back" && PIXEL_PREVIOUS=$previous
    fi
fi
chmod 755 "$run" . app || bad
chmod 644 app/* || bad
allowed || exit 1
supervise() {
    trap 'rm -rf "$run"' EXIT
    trap 'kill -TERM "$child" 2>/dev/null; wait "$child"; exit 1' HUP INT TERM
    # A remote launch must survive the SSH session closing.
    [ "$mode" = --run ] || trap '' HUP
    "$@" ./reader &
    child=$!
    exec 9>&-
    tidy=
    if [ -n "$later" ]; then
        (
            trap 'rm -rf "$stage"' EXIT
            # The sleep can outlive this. It must not hold the caller's output.
            sleep 30 </dev/null >/dev/null 2>&1
            kill -0 "$child" 2>/dev/null && cd "$run" && snapshot && sweep
        ) &
        tidy=$!
    fi
    wait "$child"
    status=$?
    [ -z "$tidy" ] || { kill "$tidy" 2>/dev/null; wait "$tidy" 2>/dev/null; }
    case "$status" in
        0|3) exit 0;;
        # After a signal the pilot may still need panel to restore the screen.
        # The next tap reclaims the run once its processes have left.
        *) if [ "$status" -gt 128 ]; then trap - EXIT; exit "$status"; fi
           bad "The desk launcher could not start.";;
    esac
}
trap - EXIT
if [ "$mode" = --run ]; then
    supervise
else
    supervise setsid </dev/null >/dev/null 2>&1 &
fi
# Pixel USB supports doctor and link
