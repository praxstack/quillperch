# Offline browser experiment

This disposable test checks a browser hypothesis. It is separate from the hosted product. It never invokes the panel helper, changes sleep behavior, contacts a Mac or opens the normal desk. It writes one orientation marker under its own loopback browser key. It cannot prove durable file storage, full-screen behavior, migration or automatic sync.

## Read-only sleep and window checks

Use a separate executable test directory on an already awake Kindle. Put
`sleep-screen.sh` and the ARM `panel` from this build there. Leave the installed
copy alone. From that directory in a local shell run

```sh
sh ./sleep-screen.sh
./panel observe 180
```

The first command prints at most 27 lines. `yes` means the check matched and
`?` means it failed or could not be read. A run without `complete` gives no result.
It needs BusyBox with `pipefail` and `timeout -s KILL SECONDS`. Each command
gets one second and the whole check gets 15 seconds, including suspend.

* The three tool labels check file presence only. `firmware` checks 5.18.1.1.1.
  `model_file` and `x_socket` check for a readable model file and local X socket.
* The screen checks look for 8 bits per pixel, 608 bytes per row, zero pan,
  a virtual size of 600 to 608 by at least 800, and a 600 by 800 mode.
  Use `modes` when `mode_empty` is yes.
* Power checks cover active state, Home, sleep prevention released, charge
  above 15% and whether charging has stopped. Kernel version, the wake
  capability bit and the two RTCs give clues only. `alarm` means readable,
  `enabled` means wake enabled and `pending` means a numeric alarm was seen.

The second command samples about twice a second. Use the power button yourself
to sleep and wake within the observation period. Neither tool changes power
or draws. The default is 60 seconds. Valid durations are 1 through 180.

* `boot_ms` includes suspend and `active_ms` excludes it. Both count from boot.
  `power` shows a state change. A failed read gives `unknown`.
* `window` shows an addition, change or disappearance with hexadecimal ID and
  parent, position relative to that parent, pixel size, map state, window
  manager override flag, filtered class and sibling stack (zero at bottom).
  `gone` uses the last known details. Only the layer letters and selected fixed
  names can appear from a title. A dash means withheld or absent.
* Only the class `Mesquite` can appear by name. Unrecognized classes and power
  states get separate numbers in order of first sight, `other1` through `other64`
  for each run. Further values print as `other`. A change between two of those
  values still produces a line.
* `end` gives the reason. Wake, elapsed time including suspend, or the
  2,048-line limit end a normal run. Clock and X errors or an X timeout
  mean incomplete evidence. Closing output stops the observer. An independent
  check reads the boot clock every 50 ms. Once it sees the time limit, it
  allows 750 ms of boot time for a normal exit. If still stuck, the observer
  exits with status 1, possibly without an `end` line.

## Desktop reproduction

From the repository root run `uv run --with playwright==1.66.0 python test_probe.py` with Chromium and Go installed. This builds a temporary executable, verifies exclusive binding to IPv4 loopback port 8788, tests tap targets in three orientations at both heights, reloads the marker and restarts the process. For manual use run `cd kindle && go run ./probe`, then open the loopback URL printed by the process. Use an isolated browser profile.

## Physical test protocol

Use a spare compatible reader or first protect the existing journal and unsaved drafts. Opening the browser can replace its only tab. Never try this on an unprotected profile. Use only an already configured, authorized device. Exit the existing desk normally and confirm the original sleep setting. Do not change networking, boot settings or credentials.

Build from the kindle directory with `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /tmp/reader-probe ./probe`. Verify the checksum after transfer into a separate disposable test location. Never replace the installed launcher. Use an existing local device launcher to run the binary with `--open-reader` while the Mac is unavailable and Wi-Fi is off. The regular browser should display **Offline reader check**. A port conflict must stop launch. If it fails, record the failure without modifying firmware.

1. Time the first responsive tap. Use only the word TEST in the keyboard field. Touch Left, Right and Portrait. Record whether text entry is physically aligned and whether the page fits.
2. Save a marker, reload, exit, then relaunch. Verify the orientation and restored marker. Repeat after an authorized restart. Check that the normal reader controls remain available.
3. Exit test stops the listener and leaves an inert page. Return through the ordinary reader controls. When launched from the reader, the helper stops after one minute if the page does not confirm JavaScript startup. A request alone cannot extend that window. Once startup is confirmed, the overall ten-minute deadline still applies. Remove only the disposable test artifact. Never clear browser storage.

Any blocked offline launch or inaccessible exit stops the browser rollout. A successful desktop run is insufficient for this decision.

## One-tap check for a compatible script launcher

Use a separate test folder on a protected spare reader. If either destination already exists, stop and inspect it. From the source tree, build the ARM probe as above. Copy that binary to a new `pixel-check/probe` on the exposed USB drive. Compare its SHA-256 with the original. Copy [PixelCheck.sh](PixelCheck.sh) to `documents/PixelCheck.sh` last, verify the copy and eject the reader. Leave the installed desk and its configuration untouched.

Choose **Pixel Offline Check** in the reader launcher. The script takes the display lock and runs the isolated storage check first. It stops on a storage failure. It also checks whether system Lua can load the bridge module, without opening a client. The browser check can still run if Lua is missing. Complete the steps above, then reconnect over USB and inspect `pixel-check/result.txt`. The report identifies whether the listener started, the browser launch command returned, the page was requested and its JavaScript sent a fixed, same-origin startup signal. These last two signals are recorded once per session. A page request alone cannot prove the page was drawn. The browser can reject a URL before any request reaches the listener. On firmware 5.18.1.1.1 it does, with an Invalid Protocol box. The browser refuses `127.0.0.1` and `desk.localhost`, and typing the address does not help. The [offline desk](../reader/README.md) opens in the system app runner instead, so this browser check is kept only for other models. The report distinguishes a browser exit request from the ten-minute deadline. It contains no typed text, pairing data or desk contents. An absent report may mean the launcher never started or the lock was busy. If you see an older report, verify its modification time.

A missing Lua module blocks the offline pilot. A successful module load alone does not verify the browser handoff. Remove only the test script and the disposable folder you created after the check ends. Keep any failed storage fixture for investigation.

## Separate storage check

Run `go run ./probe --check-storage /tmp` from the kindle directory to exercise a new temporary fixture on the selected volume. The ARM binary accepts the same `--check-storage DIRECTORY` arguments on a protected test reader. Use an existing writable directory on the intended data volume. This mode never opens the browser or changes display power. It creates two generation files in a unique subdirectory, commits three synthetic updates, reopens after each and removes its own fixture on success. A failed filesystem operation may leave an isolated test directory. Stop rollout if locking, readback, rename or directory sync fails.

The [storage package](../internal/store/store.go) is separate from the hosted desk. Run `go test -race -count=1 ./...` on a supported development machine. The tests interrupt a child process at seven stages, inject filesystem errors, exercise concurrent writers and check corruption recovery. Neither process termination nor a successful readback establishes power-loss behavior on reader flash.
