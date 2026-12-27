package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Filled by build.py from the same checked staging tree as the USB zip.
//
//go:embed reader.tar
var readerTar []byte

const checkDevice = `# pixel check
sh -s -- --check || exit 14
[ -d /mnt/us/documents ] && [ -w /mnt/us ] || exit 1
[ "$(lipc-get-prop com.lab126.powerd state)" = active ] || exit 10
[ "$(lipc-get-prop com.lab126.appmgrd activeApp)" = com.lab126.KPPMainApp ] || exit 11
if [ -f /var/local/pixel-companion/peer.pem ]; then echo paired; fi
`

// Hold the same lock as the tile across each mutation. Also check older
// launchers and any helper still shutting down after its parent exited.
const maintenance = `
exec 9>/tmp/pixel-tile.lock
flock -n 9 || exit 15
` + readerChecks + `
[ -z "$reader$pilot" ] || exit 15
set -eu
cd /mnt/us
`

const idleReader = "# pixel idle\n" + maintenance

const freshMarker = `
mark_fresh() {
    [ ! -L pixel-desk.fresh ] || exit 1
    if [ ! -s pixel-desk.fresh ]; then
        rm -f pixel-desk.fresh
        (set -C; echo 'Pixel Companion' >pixel-desk.fresh)
    fi
    [ -f pixel-desk.fresh ] && [ -s pixel-desk.fresh ] || exit 1
    echo 'Pixel Companion' | cmp -s - pixel-desk.fresh || exit 1
    sync
}
`

const backupDevice = "# pixel backup\n" + maintenance + freshMarker + `
files="pixel-data pixel-offline pixel-desk.used documents/OfflineDesk.sh START-HERE.txt SHA256SUMS"
need=20480 # the install unpacks its own copy next
for file in $files; do
    [ -e "$file" ] || continue
    size=$(du -sk "$file")
    need=$((need + ${size%%[!0-9]*}))
done
free=$(df -Pk . | awk 'END {print $4}')
[ "$free" -gt "$need" ] || exit 19
# A pair alone may predate the very first launch. A saved copy may not.
first_visit() {
    for path in pixel-backups pixel-desk.used pixel-data/desk pixel-offline/desk /var/local/pixel-companion/before-*.json; do
        [ ! -e "$path" ] && [ ! -L "$path" ] || return 1
    done
    peer=/var/local/pixel-companion/peer.pem
    [ ! -L "$peer" ] && { [ ! -e "$peer" ] || [ -f "$peer" ]; }
}
if first_visit; then mark_fresh; fi
mkdir -p pixel-backups
out=$(mktemp -d pixel-backups/save.XXXXXX)
trap 'rm -rf "$out"' EXIT
trap 'exit 1' HUP INT TERM
for file in $files; do
    [ -e "$file" ] || continue
    mkdir -p "$out/$(dirname "$file")"
    cp -R "$file" "$out/$file"
    diff -r "$file" "$out/$file" >/dev/null
done
sync
trap - EXIT HUP INT TERM
# The writing stays for good. Only the newest three also keep the programs,
# which are nearly all of a copy. pixel-versions holds the last two as well.
ls -dt pixel-backups/save.?????? | tail -n +4 | while read -r old; do
    [ -d "$old/pixel-offline" ] && [ ! -L "$old" ] && [ ! -L "$old/pixel-offline" ] || continue
    rm -f "$old/pixel-offline/reader" "$old/pixel-offline/pilot" "$old/pixel-offline/panel"
done || :
`

const clearInstalls = `
for dir in pixel-install.??????; do
    [ -d "$dir" ] && [ ! -L "$dir" ] || continue
    rm -rf "$dir"
done
`

// Only the build's tar is sent. Publish individual files, with the manifest
// last. A disconnect during publication leaves the previous desk untouched
// and the tile refuses to run a mixed version.
const installDevice = "# pixel install\n" + maintenance + clearInstalls + `
stage=$(mktemp -d pixel-install.XXXXXX)
trap 'rm -rf "$stage"' EXIT
tar -xf - -C "$stage"
(cd "$stage" && sha256sum -c SHA256SUMS >/dev/null)
sync
mkdir -p documents pixel-offline/app
tile=documents/OfflineDesk.sh
listing() { sed -n '/^# Name:/p;/^# Author:/p;/^# Icon:/p;/^umask/q' "$1" | sha256sum; }
relist=pixel-offline/relist
if [ -f "$tile" ] && [ "$(listing "$tile")" != "$(listing "$stage/$tile")" ]; then
    : >"$relist"
    sync
fi
while read -r sum name; do
    [ ! -d "$name" ]
    mv -f "$stage/$name" "$name"
done <"$stage/SHA256SUMS"
mv -f "$stage/SHA256SUMS" SHA256SUMS
sha256sum -c SHA256SUMS >/dev/null
rm -f pixel-versions/back
sync
# The Kindle's library cannot change an entry it already has: a new name or
# cover fails in its database. It has to see the tile go and come back. The desk
# is installed by now, so a library that does not answer is no failure. The
# marker stays until this is done, so a setup that was cut off does it next time.
if [ -e "$relist" ]; then
    scan() { lipc-set-prop com.lab126.scanner reScanFile "/mnt/us/$tile" >/dev/null 2>&1 || :; sleep 4; }
    trap '[ -e "$tile" ] || mv "$stage/tile" "$tile"; rm -rf "$stage"' EXIT
    trap 'exit 1' HUP INT TERM
    mv "$tile" "$stage/tile"
    scan
    mv "$stage/tile" "$tile"
    scan
    rm -f "$relist"
    sync
fi
`

const uninstallDevice = "# pixel uninstall\n" + maintenance + clearInstalls + `
[ ! -L pixel-versions ] || exit 1
for dir in pixel-versions/new.??????; do
    [ -d "$dir" ] && [ ! -L "$dir" ] || continue
    rm -rf "$dir"
done
remove_program() (
    cd "$1"
    if grep -q '  documents/OfflineDesk.sh$' SHA256SUMS 2>/dev/null; then
        if grep -Eq '^(Quillperch|Pixel Companion)$' START-HERE.txt 2>/dev/null; then rm -f START-HERE.txt; fi
        rm -f SHA256SUMS
    fi
    rm -f documents/OfflineDesk.sh pixel-offline/reader pixel-offline/pilot pixel-offline/panel pixel-offline/relist \
        pixel-offline/app/config.xml pixel-offline/app/index.html pixel-offline/LICENSE \
        pixel-offline/XGB-LICENSE pixel-offline/Go-LICENSE pixel-offline/CLDR-LICENSE
    rmdir pixel-offline/app pixel-offline 2>/dev/null || :
)
remove_program .
for dir in pixel-versions/*; do
    id=${dir##*/}
    case "$id" in *[!0-9a-f]*) continue;; esac
    [ "${#id}" = 64 ] && [ -d "$dir" ] && [ ! -L "$dir" ] || continue
    remove_program "$dir"
    rmdir "$dir/documents" "$dir" 2>/dev/null || :
done
rm -f pixel-versions/current pixel-versions/previous pixel-versions/back pixel-versions/status pixel-versions/stamp
rmdir pixel-versions 2>/dev/null || :
sync
`

const deleteDesk = "# pixel delete\n" + maintenance + freshMarker + `
[ ! -e pixel-offline/desk ] || [ ! -e pixel-data/desk ] || exit 20
mark_fresh
rm -rf pixel-offline/desk pixel-data/desk
rm -f pixel-desk.used
rmdir pixel-offline pixel-data 2>/dev/null || :
sync
`

func (x *tool) findReader() (kindle, error) {
	k, err := x.connection()
	if err != nil {
		if _, e := os.Lstat(x.connectionFile()); !os.IsNotExist(e) {
			return k, err
		}
		// Never try an entire subnet or accept a new host key.
		k = kindle{Host: "root@kindle.local"}
	}
	_, err = k.run("true")
	return k, err
}

func cmdSetup(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "setup"); err != nil {
		return nil, err
	}
	k, err := x.findReader()
	if err != nil {
		return nil, err
	}
	_, downgrade := opt["downgrade"]
	if _, ok := opt["dry-run"]; ok {
		// A plan that never looked at the Kindle could never look wrong.
		have, answered := k.installed()
		plan := "On the Kindle now: " + have + ". "
		if !answered {
			plan = "The version on the Kindle could not be read, so setup will refuse unless you add --downgrade. "
		} else if have == "" {
			plan = "On the Kindle now: no Quillperch that can be read. "
		}
		plan += "This copy of pixel installs " + version + ". "
		if olderVersion(version, have) {
			plan += "That is older, so setup will refuse unless you add --downgrade. "
		}
		plan += "Steps: check that the Kindle desk is closed, back up the current copy, install Quillperch, pair or check the existing pair, open both desks."
		return &answer{map[string]any{"plan": plan, "installed": have, "installs": version}, plan}, nil
	}
	archive := tar.NewReader(bytes.NewReader(readerTar))
	var tile []byte
	for {
		header, err := archive.Next()
		if err != nil {
			return nil, internal("Build pixel with kindle/pixel/build.py to include the Kindle files.")
		}
		if header.Name == "documents/OfflineDesk.sh" {
			tile, err = io.ReadAll(archive)
			if err != nil {
				return nil, internal("The Kindle files are incomplete.")
			}
			break
		}
	}
	status, err := k.stream(checkDevice, tile)
	if err != nil {
		return nil, err
	}
	// A second copy of pixel in ~/.local/bin does not change when the Mac
	// app updates. It used to put its older build over a newer Kindle and
	// then say that both desks were open.
	if have, answered := k.installed(); !downgrade && !answered {
		return nil, refused("The version on the Kindle could not be read, so it may be newer than "+version+".",
			"Wake the Kindle and try again, or add --downgrade to install "+version+" whatever is there.")
	} else if !downgrade && olderVersion(version, have) {
		return nil, refused("The Kindle has Quillperch "+have+". This copy of pixel would put back "+version+".",
			"Use the pixel that came with your Mac app, or add --downgrade to install the older one.")
	}
	if !hasPython() {
		return nil, refused("Setup needs Python 3 to pair the desks.", "Install it, or copy the files over USB and pair with: pixel pair --code")
	}
	if _, err = os.Lstat(x.connectionFile()); os.IsNotExist(err) {
		if _, err = cmdConnect(x, []string{k.Host}, nil); err != nil {
			return nil, err
		}
	}
	if _, err = k.run(idleReader); err != nil {
		return nil, err
	}
	if _, err = k.run(backupDevice); err != nil {
		return nil, err
	}
	if _, err = k.stream(installDevice, readerTar); err != nil {
		return nil, err
	}
	action := "pair"
	if strings.TrimSpace(string(status)) == "paired" {
		action = "addresses"
	}
	if _, err = x.pair(k, action); err != nil {
		return nil, err
	}
	return &answer{map[string]any{"paired": true, "installed": true}, "Both desks are open. On a new Kindle, tap Start a new desk."}, nil
}

func cmdUninstall(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "uninstall"); err != nil {
		return nil, err
	}
	_, remove := opt["delete-desk"]
	if remove {
		if !x.json {
			fmt.Fprintln(x.out, "Type DELETE to remove your saved Kindle desk. Backups stay.")
		}
		line, err := bufio.NewReader(x.in).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "DELETE" {
			return nil, refused("The desk was kept.", "")
		}
	}
	k, err := x.findReader()
	if err != nil {
		return nil, err
	}
	for _, step := range []string{idleReader, uninstallDevice} {
		if _, err = k.run(step); err != nil {
			return nil, err
		}
	}
	message := "Quillperch was removed. Your desk and pairing were kept."
	if remove {
		if _, err = k.run(deleteDesk); err != nil {
			return nil, err
		}
		message = "Quillperch and the saved desk were removed. Backups and pairing were kept."
	}
	return &answer{map[string]any{"deleted": remove}, message}, nil
}

const doctorDevice = `# pixel doctor
tile=/mnt/us/documents/OfflineDesk.sh
if grep -qx '# Pixel USB supports doctor and link' "$tile" 2>/dev/null && sh -n "$tile"; then
    sh "$tile" --doctor || echo '{"error":"copy"}'
else
    echo '{"error":"copy"}'
fi`

// The list names every program file with its hash, so its own hash names the build.
const packageDevice = "# pixel package\nsha256sum </mnt/us/SHA256SUMS"

// packageHash is the build inside this pixel, or "" when it has none.
func packageHash() string {
	archive := tar.NewReader(bytes.NewReader(readerTar))
	for {
		header, err := archive.Next()
		if err != nil {
			return ""
		}
		if header.Name == "SHA256SUMS" {
			data, err := io.ReadAll(archive)
			if err != nil {
				return ""
			}
			return fmt.Sprintf("%x", sha256.Sum256(data))
		}
	}
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)

// installed is the version on the Kindle, or "" when it has none to report.
// answered is false when the Kindle gave no report at all, so a newer build
// may be there unseen.
func (k kindle) installed() (version string, answered bool) {
	var r struct{ Version string }
	data, err := k.run(doctorDevice)
	if err != nil || json.Unmarshal(data, &r) != nil {
		return "", false
	}
	if !versionPattern.MatchString(r.Version) {
		return "", true
	}
	return r.Version, true
}

// olderVersion reports whether a comes before b. An unreadable version is
// never older or newer than anything.
func olderVersion(a, b string) bool {
	if !versionPattern.MatchString(a) || !versionPattern.MatchString(b) {
		return false
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range x {
		p, _ := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if p != q {
			return p < q
		}
	}
	return false
}

func cmdDoctor(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "doctor"); err != nil {
		return nil, err
	}
	k, err := x.findReader()
	if err != nil {
		return nil, err
	}
	data, err := k.run(doctorDevice)
	if err != nil {
		return nil, err
	}
	var r struct {
		Version        string
		Firmware       string
		Battery        int
		Free, LastSync int64
		Paired         bool
		Error          string
	}
	if json.Unmarshal(data, &r) != nil {
		return nil, internal("The Kindle could not provide a report.")
	}
	if r.Version == "" && r.Error == "copy" {
		// Exit 0 here let "pixel doctor && ..." carry on with a half-copied Kindle.
		return nil, &problem{exitRefused, "copy", "The Kindle files are missing or incomplete.", "Install them again with: pixel setup"}
	}
	if !versionPattern.MatchString(r.Version) {
		return nil, internal("The Kindle could not provide a report.")
	}
	if !regexp.MustCompile(`^[0-9]{1,5}(?:\.[0-9]{1,5}){1,5}$`).MatchString(r.Firmware) {
		r.Firmware = ""
	}
	switch r.Error {
	case "away", "pair", "clock", "copy", "update", "timer", "storage", "display", "lost":
	default:
		r.Error = ""
	}
	out := map[string]any{"pixel": version, "version": r.Version, "firmware": r.Firmware, "battery": r.Battery, "free": r.Free, "lastSync": r.LastSync, "paired": r.Paired, "error": r.Error}
	// A trial build calls itself by the same version as the release.
	if want := packageHash(); want != "" {
		if have, err := k.run(packageDevice); err == nil {
			out["shipped"] = strings.HasPrefix(string(have), want+" ")
			if out["shipped"] == false {
				out["note"] = "The Kindle runs a build that this copy of pixel did not ship."
			}
		}
	}
	report, _ := json.MarshalIndent(out, "", "  ")
	return &answer{out, string(report)}, nil
}
