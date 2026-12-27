#!/bin/sh
# Keep the reader address and all SSH credentials outside this repository.
set -eu
host=$(cat "$HOME/Library/Application Support/KindleDesk/reader-host")
case "$host" in
    ''|*[!0-9.]*) echo 'Expected a Kindle IPv4 address in reader-host.' >&2; exit 1 ;;
esac
if ! awk -v ip="$host" 'BEGIN {
    if (split(ip, a, /[.]/) != 4) exit 1
    for (i=1; i<=4; i++) if (a[i] !~ /^(0|[1-9][0-9]*)$/ || a[i]>255) exit 1
    if (a[1]==0 || a[1]==127 || a[1]>=224) exit 1
}'; then
    echo 'Expected a canonical reader IPv4 address.' >&2
    exit 1
fi
interfaces=$(/sbin/ifconfig)
if printf '%s\n' "$interfaces" | awk -v target="$host" '$1=="inet" && $2==target {found=1} END {exit !found}'; then
    echo 'This address now belongs to the Mac. Check the Kindle Wi-Fi SSH screen.' >&2
    exit 1
fi
exec ssh -o StrictHostKeyChecking=yes -o ConnectTimeout=6 "root@$host" 'sh /mnt/us/documents/PixelCompanion.sh'
