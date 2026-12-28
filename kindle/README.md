# Quillperch on a Kindle Basic

This optional launcher targets an already configured 10th-generation Kindle Basic in portrait, with a working shell launcher and the Kindle Chromium browser. It uses the reader's own interactive browser at the existing Mac address. No screenshot service, firmware update or boot job is required.

## Use

Choose **Quillperch** to open your existing Mac-hosted desk in one tap. The launcher supplies the address. **Pixel Offline Check** is a separate diagnostic. If it reports “Invalid protocol”, dismiss the warning, return to the launcher and allow up to a minute for the failed check to release the display lock. Keep your browser storage and pairing intact.

Start the Mac server and keep it awake on trusted Wi-Fi. Run **Quillperch** from the device's script launcher, or double-click **Launch Kindle.command** on the Mac with SSH enabled. The Mac shortcut needs the reader's numeric IPv4 address in `~/Library/Application Support/KindleDesk/reader-host` and a previously verified host key. It uses the system SSH client. No password is saved. Wi-Fi SSH can be turned off while the dashboard is running.

Tap **Exit desk** to return to the normal browser. Allow a few seconds. Launch the script again to resume native fullscreen. The regular Desk mode button uses browser capabilities only. Use **Mac linked** to check the age and source of calendar and timer data.

## Build and install

With Go 1.23 or later, run from this directory.

```sh
go mod verify
go vet ./...
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /tmp/pixel-panel .
```

Copy the executable as `/mnt/us/pixel-desk/panel` and the launcher as `/mnt/us/documents/PixelCompanion.sh`. Make both executable. Write the Mac's HTTP origin, including port and without a trailing slash, on one line in `/mnt/us/pixel-desk/server`. Keep that file private. Start with `sh /mnt/us/documents/PixelCompanion.sh`. Pair through the on-screen form using the Mac's one-time code. Keep the same origin to retain local browser data.

## Operational limits

The launcher checks the foreground app, battery and a short-lived session heartbeat. A heartbeat only controls display lifetime. It cannot read calendar or timer data. Only one native panel is supported at a time. The launcher checks the [screen size](../docs/KINDLES.md), saves the top edge of the browser window and expands it above the search bar. Exit puts the window back.

The session temporarily requests sleep prevention. Normal exit restores the browser and releases a sleep override acquired by the launcher. Leaving the browser, a low battery (15% or less), loss of the heartbeat or prolonged Mac unavailability also ends the session. Wi-Fi and an active browser consume battery. The launcher does not start on boot. A forced process kill can skip cleanup. If the launcher owned the override and it remains set after a crash, run `lipc-set-prop com.lab126.powerd preventScreenSaver 0` and `/mnt/us/pixel-desk/panel leave` on the reader. To uninstall, exit first, then remove the two installed files and the server address file.

## Physical checks

On the 10th-generation Basic running 5.18.1.1.1, direct framebuffer inspection showed the clock, companion, all four priorities, timer and footer. Exit restored the 680-pixel browser viewport and changed sleep prevention from 1 to 0. Relaunch returned to 800 pixels and 1. The on-device keyboard accepted the pairing code. The reader confirmed the saved Google snapshot. The test did not span the normal one-hour sleep timeout. An active desktop session and continuously refreshed EventKit data remain unverified.

## Mac login and address changes

The optional macOS entry point `home_desk.py` watches the system network signature on Wi-Fi en0 and Ethernet en4. Check your interface names first. From the project directory on the intended trusted network, this records the current Wi-Fi signature once in the private application folder.

```sh
umask 077
python3 - <<'PY'
import home_desk as home
signature = home.links()["en0"][1]
home.ROUTER.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
with home.ROUTER.open("x") as out:
    out.write(signature + "\n")
PY
python3 home_desk.py
```

For automatic startup, set the user LaunchAgent's ProgramArguments to the absolute Python executable and the absolute path to `home_desk.py`, with RunAtLoad and KeepAlive enabled. Omit the old address argument. Run only one server. This starts after account login. It cannot serve while the Mac is powered off or asleep. Restart the job after changing the trusted signature. To roll back, stop the job and restore the prior LaunchAgent and server at the original origin.

The service checks every ten seconds. It opens individual sockets for matching home addresses and closes stale listeners. This filter can lag a network transition and cannot authenticate a network. The trusted LAN and pairing requirements still apply. The server accepts its exact numeric host or the current lowercased Mac local hostname with the configured port. Check that hostname with `scutil --get LocalHostName` and append `.local`. Only adopt a hostname for a new setup after testing name resolution on the reader. Existing journals remain scoped to the old URL.

After a reader reboot start Quillperch from its script menu. The launcher never modifies boot settings. If the Mac shortcut rejects a self-address, check the reader's current SSH address and verify its host key before updating the private address file.

## Upgrade checks

Exit the previous session first. Back up the launcher privately, check shell syntax and transfer the update to a temporary sibling. Compare SHA-256 before renaming it into place. Launch a fresh session and confirm Exit restores the normal browser and the prior sleep setting. The launcher attempts restoration three times and reports failure in its local log. A failed server preflight leaves the browser untouched. Concurrent heartbeat keys have independent 24-second expiries.

The earlier physical checks above predate Faces and the revised cleanup path. Browser simulations and shell mocks cover those changes. Real rotation, keyboard behavior in landscape, the new script on the reader, and sustained wake remain open.
