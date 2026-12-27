#!/bin/sh
# Name: Pixel Offline Check
# Author: Quillperch
# Separate disposable experiment. No launcher, settings or personal data writes.
dir=/mnt/us/pixel-check
if [ "${1:-}" != --run ]; then
    setsid sh "$0" --run </dev/null >/dev/null 2>&1 &
    exit 0
fi
cd "$dir" || exit 1
exec 9>/tmp/pixel-desk.lock
flock -n 9 || exit 1
umask 077
printf '%s\n' 'Started' >result.txt || exit 1
if ! ./probe --check-storage "$dir" >>result.txt 2>&1; then
    printf '%s\n' 'Storage check stopped. Original desk unchanged.' >>result.txt
    exit 1
fi
printf '%s\n' 'Opening browser check' >>result.txt
if [ -x /usr/bin/lua ] && /usr/bin/lua -e 'assert(type(require("liblipclua").init) == "function")' >/dev/null 2>&1; then
    printf '%s\n' 'Lua module available. Browser bridge unverified.' >>result.txt
else
    printf '%s\n' 'Offline pilot prerequisite missing. Check system Lua support.' >>result.txt
fi
if ./probe --open-reader >>result.txt 2>/dev/null; then
    printf '%s\n' 'Browser helper stopped.' >>result.txt
else
    printf '%s\n' 'Browser helper failed.' >>result.txt
    exit 1
fi
