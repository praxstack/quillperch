#!/bin/sh
# Read-only checks on an awake reader. At most 27 fixed lines, including complete.
exec 2>/dev/null
ulimit -c 0 || exit 1
export PATH=/bin:/usr/bin:/sbin:/usr/sbin LC_ALL=C
exec busybox timeout -s KILL 15 busybox sh -c '
set -o pipefail || exit 1
# Read in this shell so a failed check stops the entire run. Keep seconds
# separate from hundredths so even a long uptime fits 32-bit arithmetic.
read_clock() {
    read -r uptime idle < /proc/uptime || exit 1
    case "$uptime" in *.[0-9][0-9]) ;; *) exit 1 ;; esac
    sec=${uptime%.*}
    case "$sec" in ""|*[!0-9]*|0?*|??????????*) exit 1 ;; esac
    # Avoid interpreting 08 or 09 as octal.
    frac=1${uptime#*.}
}
read_clock
limit=$((sec + 15))
limit_frac=$frac
prev=$sec
prev_frac=$frac
check_clock() {
    read_clock
    case $((sec < prev || (sec == prev && frac < prev_frac))) in 1) exit 1 ;; esac
    case $((sec > limit || (sec == limit && frac >= limit_frac))) in 1) exit 1 ;; esac
    prev=$sec
    prev_frac=$frac
}
timed() { busybox timeout -s KILL 1 "$@"; }
mark() {
    if [ "$2" = 0 ]; then echo "$1=yes"; else echo "$1=?"; fi
}
has() {
    check_clock
    tag=$1
    shift
    timed busybox "$@" >/dev/null
    mark "$tag" "$?"
}
prop() {
    check_clock
    timed lipc-get-prop "$2" "$3" | timed busybox head -c 64 | timed busybox grep -Eq "$4"
    mark "$1" "$?"
}
for tool in xwininfo xprop lipc-probe; do
    found=1
    for dir in /usr/bin /bin /usr/sbin /sbin; do
        check_clock
        if timed busybox test -f "$dir/$tool"; then found=0; break; fi
    done
    mark "$tool" "$found"
done
f=/sys/class/graphics/fb0
has firmware grep -Eq "^Kindle 5[.]18[.]1[.]1[.]1( |$)" /etc/prettyversion.txt
has model_file test -r /proc/device-tree/model
has x_socket test -S /tmp/.X11-unix/X0
has depth grep -qx 8 "$f/bits_per_pixel"
has stride grep -qx 608 "$f/stride"
has pan grep -qx 0,0 "$f/pan"
has size grep -Eq "^60[0-8],([89][0-9]{2}|[1-9][0-9]{3,})$" "$f/virtual_size"
check_clock
v=$(timed busybox head -c 64 "$f/mode") && [ -z "$v" ]
mark mode_empty "$?"
for m in mode modes; do
    has "$m" grep -Eq "^[A-Za-z]:600x800[pia]-[0-9]+$" "$f/$m"
done
p=com.lab126.powerd
prop active "$p" state "^active$"
prop home com.lab126.appmgrd activeApp "^com[.]lab126[.]KPPMainApp$"
prop released "$p" preventScreenSaver "^0$"
prop above15 "$p" battLevel "^(1[6-9]|[2-9][0-9]|100)$"
prop not_charging "$p" isCharging "^0$"
has kernel_3_11_plus grep -Eq "^([4-9]|[1-9][0-9]+|3[.](1[1-9]|[2-9][0-9]))[.]" /proc/sys/kernel/osrelease
has wake_bit grep -Eq "^CapEff:[[:space:]]*[[:xdigit:]]*[89a-fA-F][[:xdigit:]]{8}$" /proc/self/status
for n in 0 1; do
    r=/sys/class/rtc/rtc$n
    has rtc"$n"_alarm test -r "$r/wakealarm"
    has rtc"$n"_enabled grep -qx enabled "$r/device/power/wakeup"
    has rtc"$n"_pending grep -Eq "^[0-9]+$" "$r/wakealarm"
done
check_clock
echo complete
'
