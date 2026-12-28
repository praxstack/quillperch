# The first, browser version

Quillperch began as a web page that a Mac served to the Kindle's browser. The [current version](../README.md) runs on the Kindle itself and needs no server. This page is for anyone who still uses the first one.

## Run locally

Use Python 3.11 or newer on macOS. The server uses only the standard library. From this directory run `python3 desk.py` and open http://127.0.0.1:8787/ on your Mac. For a Kindle, use the actual Wi-Fi IPv4 address instead. On a Mac with Wi-Fi on en0, the following prints the address and starts the service.

```sh
ip=$(ipconfig getifaddr en0) || exit 1
echo "http://$ip:8787/"
python3 desk.py "$ip"
```

For a Kindle with the launcher installed, tap **Quillperch**. For a browser-only first setup, open the printed URL on the same trusted network and bookmark it. Keep the Mac awake for page loads and fresh data. Reserve its address on the router if possible. The browser stores entries per origin, so changing the address or port hides the old entries. Clearing browser storage erases them. Keep one tab open per reader.

**Desk mode** requests fullscreen and a wake lock separately. Read the status after it settles. “Full · may sleep” means the browser entered fullscreen but the OS may still sleep. “Window” means browser controls remain. Tap Exit desk to leave. A wake lock requires a supported secure context. Expect ordinary Wi-Fi HTTP to lack one. The browser alone cannot override system sleep.

## Clock and orientation

Tap **Faces** beside **Themes**. Choose Digital, Analogue or Combined, then 12 h with AM/PM or 24 h. Pick a round clock from seven designs and a digital one from four, flip clock included. The flip clock always has four cards, so 6:11 shows as 06:11. Under your priorities chooses the timer, your next three calendar events, or the events until a timer starts. The five illustrated desks always show the timer. Left and Right turn the desk a quarter turn. Open Faces again and tap Portrait to return. On a rotated reader, focusing a field temporarily turns the editor upright. Tap **Back to landscape** to keep editing sideways. Saving a priority returns to the chosen layout. The physical keyboard still needs testing on the reader. The dial advances by the minute. The selected format applies to the clock, daylight, calendar, source checks and air quality. Duration labels stay in minutes.

Daily quote offers Off, Daily mix, Start small, Focus, Consistency and Hard days. **Another quote** cycles the offline lines. The choice survives reload and advances with the desk date. In Pixel, active timers take precedence over a quote. **Plan saved** reopens the evening plan. Unsaved planning edits survive a visit to Faces within the open page. Save before reloading.

The native launcher starts with Combined, 12 h, Start small and Portrait only when all four settings are absent. Other clients start with Digital, 24 h, Off and Portrait. These choices are independent of theme.

## Recovery after a restart

If the old desk is still open, protect unsaved drafts first. Leave the tab open until the original host has been verified. Do not visit an address that another device now owns. A router reservation can help restore the former address. Keep the port and protocol unchanged. Reserve a different address for the Kindle if using the optional SSH shortcut. Launching from the Kindle does not require SSH. If a previous address belongs to another device, avoid opening the old URL until the reservation is restored.

**If the hosted desk is still open**, look under **Themes → Back up this desk**. Once this version has loaded, the button works even if Wi-Fi drops. It downloads the last saved data from this browser. Check Downloads for `pixel-companion-desk.json` and keep it private. If the button is missing or the download fails, leave the tab open. Do not refresh an old desk at an address that might now belong to another device. The native Mac app has its own backup controls.

**Read-only export** uses the original browser profile. Once you have verified the original server and protected any open drafts, open `/recover` at that exact origin with this version of the server. This separate page reads the saved desk before normal initialization. Download the JSON privately and keep the original. The file contains sensitive study data. A download alone does not prove a restore. Kindle browser download support is unverified. If unavailable, leave the profile intact. Never put a backup in a bug report.

For a Mac that moves between home Wi-Fi and Ethernet, the [home listener](../kindle/README.md#mac-login-and-address-changes) follows matching links after login. Browser data and cookies stay with their original host. An address change can make an existing journal appear empty. Do not re-pair or clear data to fix that. A fresh reader can start with the Mac’s local hostname if its browser and launcher both resolve it.

## Daily use

- Tap the animal to rotate cat, rabbit, owl, fox, bear, penguin and frog. Under Themes, choose from ten looks. Bookshelf puts your priorities on book spines. Typewriter puts the controls on round keys. Blueprint is a measured drawing, Botanical opens a flower for each finished priority, and Month poster shows the whole month. All five use a digital clock and keep your watch face for the other looks. In Pixel, Daily changes switches the time-based styling on or off. Morning starts at 05:00, study at 10:00, evening at 18:00 and quiet hours at 22:00. Focus, break and completing all four priorities also change the illustration.
- A new desk has four blank slots. Tap a priority to edit or the square to check it. Reflect & plan keeps a note and prepares tomorrow's four. At midnight the checks reset. Without a new plan, the same priorities repeat.
- Select 25 or 50 minutes, or a five-minute break, then Start. Choosing another preset resets the local countdown. Remaining minutes round up. Week counts completed local focus blocks. This page does not ring alarms.
- Revise starts with seven example cards. Again returns in ten minutes, Hard in one day and Good doubles the interval up to 90 days. Add your own prompts. Calendar entries made on the reader never write back to the Mac.

## Pair one reader

Only use pairing on a trusted Mac and trusted Wi-Fi. The LAN page is plain HTTP. A network observer could intercept the code, cookie or data. Cookies also share the host across ports. Do not forward this port to the internet. The web server accepts its literal bound address, not arbitrary hostnames.

1. On the Mac, double-click **Pair Kindle.command** or run `python3 pairing.py` in a terminal.
2. Tap **Pair Mac** on the desk and enter the eight digits. A code expires in five minutes or after five wrong guesses. Successful pairing replaces any previously paired reader.
3. Tap the Mac status to inspect sources or disconnect. If the reader is lost or offline, run `python3 pairing.py --revoke` on the Mac. Offline disconnect suppresses new reads and retries revocation on reconnection. A previously loaded offline screen can still show old information.

The secret is sent as an HttpOnly, SameSite cookie. The Mac stores only hashes. Other visitors can see public defaults, daylight, weather and clock offset. The personal feed routes require a valid reader cookie. Never store private credentials in this folder.

See [optional add ons](ADD-ONS.md) for sharing a timer.

### Calendar

On macOS 14 or later with Command Line Tools installed, double-click **Enable Calendar.command**. It builds the local helper if needed. Allow Calendar access in the macOS dialog. The helper requires full read access under EventKit and never writes events. Rebuilding the ad-hoc signed app may require renewed permission. To stop access, revoke the helper in System Settings under Privacy & Security, Calendars.

The helper reads calendars already synced to the Mac, including Google if configured there. It skips all-day, free, canceled and declined items. Tentative blocks count as busy. Only busy intervals spanning now through tomorrow are returned. Polling never requests permission. Calendar updates run about every four minutes, with a three-minute server cache. A stale or unavailable calendar cannot establish that you are free.

If EventKit is unavailable, an optional local Google Calendar free/busy export can supply a temporary snapshot. This has no automatic Google credential or refresh. The reader labels it Saved and shows the observation time on the Calendar screen. The private file `google-busy.json` has integer epoch seconds for `asof`, `until` and `intervals` (pairs of start and end). It expires by the supplied end time, at most 48 hours after capture. A fresh install includes no export.

### Optional weather

Private files live under `~/Library/Application Support/KindleDesk/`. Restrict this folder to your account (0700) and its data files to 0600. Without configuration the clock uses the Mac timezone. To enable Open-Meteo weather, daylight and CAMS US AQI, create `config.json` there and restart the service. Example using central London:

```json
{"latitude":51.51,"longitude":-0.13,"timezone":"Europe/London"}
```

Coordinates go to Open-Meteo, not to the reader. Public forecasts can still imply a region. Use the Mac's timezone for consistent Calendar day boundaries.

## Verify and roll back

Run `python3 -m unittest discover` and `swiftc -typecheck agenda.swift`. Browser tests require Playwright and Chromium. With uv, use `uv run --with playwright==1.66.0 playwright install chromium` if no local headless shell exists, then run the following.

```sh
uv run --with playwright==1.66.0 python test_display.py
uv run --with playwright==1.66.0 python test_pixel.py
uv run --with playwright==1.66.0 python test_faces.py
uv run --with playwright==1.66.0 python test_recovery.py
uv run --with playwright==1.66.0 python verify.py http://127.0.0.1:8787/
```

For a local upgrade, save the prior source folder first. Stop the server, restore that folder and restart at the same address. Keep the browser data intact. If running as a login job, restart the original job after restoring the source. Revoke pairing before rolling back. Hardware verification requires a physical reader, checking status and leaving the display untouched past its sleep interval. Chromium tests cannot confirm that behavior.

## Build an isolated source preview

From a reviewed commit, run `python3 distribution/build.py /tmp/Quillperch.zip` with a new output filename. The builder reads an explicit list of committed Git blobs, excludes history and personal files, and includes a checksum manifest. Extract into an empty folder and run `shasum -a 256 -c SHA256SUMS` inside Quillperch. Run the [contributor checks](../CONTRIBUTING.md) on the extracted copy. The [offline browser experiment](../kindle/probe/README.md) is separate from this hosted preview.
