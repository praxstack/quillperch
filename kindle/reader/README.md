# Quillperch on Kindle

## Copy by USB

Use a jailbroken ARMv7 Kindle with a [listed grey screen](../../docs/KINDLES.md) and a launcher that opens scripts from Documents. The built in app runner and Lua must already work. No Mac, account or network is needed. It is used daily on a tenth generation Kindle Basic with firmware 5.18.1.1.1. Other models were simulated only.

1. Unzip the Kindle zip and open the **Pixel-Reader** folder. Keep [START-HERE.txt](START-HERE.txt) with it.
2. Connect the Kindle. Copy what is in **Copy into documents** and **Copy into pixel-offline** into the Kindle's folders of those names, and the two loose files to the top of the drive, as START-HERE.txt says. The folders in the zip have other names than the Kindle's on purpose: a Mac offers only Stop or Replace for a folder that exists, and Replace on `documents` deletes your books.
3. Eject, then tap **Quillperch**. Choose **Start a new desk** or **Exit**. A new desk is saved in `pixel-data/desk`. Earlier desks in `pixel-offline/desk` stay there. Never put a second desk beside one already in use.
4. If your saved desk is missing, exit and check storage and backups. Keep `pixel-desk.used`. It lets the Kindle tell a missing desk from a first visit. Backups and pairing also help it recognize a missing desk. If both desk folders exist, neither opens. Back up both before choosing one.

## Update or go back

Back up your desk folder first. Wait for the last save and choose **Exit desk** before connecting, especially on older releases. Copy as above. An open USB release runs from a separate verified copy. Updating the program cannot change its running files or the saved desk. Some Kindles disconnect storage while USB is in use. Wait until after ejecting to edit again. If copying stops, repeat the whole copy.

When there is room, the launcher keeps two program versions in `pixel-versions`. Tap the sync button, choose **Go back**, then exit and reopen. This changes the program only. Saved work stays at its latest version. Choose **Go back** again to return to the newer version. If the older version cannot read your desk, tap **Use the newer version**, exit and reopen. Copying the same package again also selects the newer version.

For help, tap the sync button and **Save report**. Find the newest `Pixel-report` text file at the top of the Kindle drive. It lists the software versions, pairing, last sync time, battery percentage, available bytes and last known problem. A missing reading is blank or minus one. A zero time means no sync was recorded.

## Build and inspect

From the project root, run `python3 distribution/usb.py` with Python 3.11 or newer, Go 1.23 or newer and a cached copy of the pinned XGB module or a connection to fetch it. Set `GOPROXY=off` to build only from the cache. Give a new zip path as an argument to keep more than one build. The unsigned file list checks for incomplete copies. Use a trusted source. No saved desk, hosted launcher, private settings or credentials belong in this package.

Run `python3 distribution/test_usb.py` for simulated USB copies and `python3 distribution/test_candidate.py` for archive checks. Run `test_reader_launch.py`, `test_desk_recovery.py` and `test_watchdog.py` sequentially with Playwright, Chromium and Lua while the Mac desk is closed.

## How the tile opens

The helper binds only to IPv4 loopback port 8788. The reader's web browser refuses every loopback address, so the launcher starts the system app runner, `/usr/bin/mesquite`, with the two files in `pixel-offline/app`. The helper hands a single-use key to the launcher over a pipe. A second pipe passes it to the system Lua bridge, which sends it to the app window in memory. The key is excluded from command arguments, files and launcher output, and it did not appear in the system log or the runner's data folder on hardware. The page exchanges it for a local session. A trusted local OS is required.

The app runner is a 2011 WebKit. `kindle/offline/web/compat.js` and `compat.css` fill its gaps and stay inactive in current browsers. `panel keyboard` keeps the desk above the native keyboard. The app is not registered with the system, so the reader still reports Home as the active app. If the launcher itself is killed, its window stays open until the next launch or a restart.

In Faces, Auto sleeps after ten minutes without input unless charging or running a timer. The ten minutes start again on wake, when charging stops or when the timer ends. Always uses about 6% an hour on the tested model. At 15% or less on battery both settings let the Kindle manage sleep. Press the power button to sleep and return to the open desk.

If no first display heartbeat arrives within 24 seconds of watchdog startup, the session ends without acquiring a sleep override. This lets a failed page load release the launcher lock.

The bridge expects `/usr/bin/lua`, the system `liblipclua` module and the system app runner. The [KOReader Kindle backend](https://github.com/koreader/koreader/blob/master/frontend/device/kindle/device.lua) illustrates the Lua interface. KOReader is not bundled. No fallback puts a grant into a process argument. The launcher checks the screen, processor, app runner and Lua before launch. A busy port or lock, missing executable, failed bridge or invalid launch response stops startup. The launcher shows the reason on the Kindle screen only if opening fails while Home is still in front. Once the desk opens, switching apps ends the session silently.

## Sharing with a Mac

The reader works alone until it is paired. To pair, tap the sync button, then **Pair a Mac**, and type the code from **Pair a Kindle…** in the Mac menu. The reader dials the Mac at the address in the code and checks that both sides know the code before it stores anything. [`mac/pair_reader.py`](../../mac/pair_reader.py) does the same over SSH. Either way the key is made in `/var/local/pixel-companion`. The helper refuses any other folder, any owner but root, any mode but 0700 and any volume but the internal ext one, so a key can never land on the USB drive. When that folder holds a paired certificate, the launcher passes `-sync-home` and the desk dials the Mac. It never listens. Before the first meeting the desk is copied to `before-*.json` in that folder, which unpairing leaves alone. **Mac away** on the desk means the desk is working alone and will catch up.

## Recovery and verification

During normal use, tap **Exit desk** and wait for the result. **Desk closed** confirms that the supervisor finished cleanup. If **Check sleep settings** appears instead, the window closes after 8 seconds. Check sleep behavior before trying again. Keep any `display.pending` file and both saved generations.

The recovery screen offers **Exit desk** without starting the watchdog or issuing a writing capability. An unopened reader recovery grant expires after 24 seconds. The read-only recovery helper releases its port after two minutes even if the tab disappears. Reopen from the launcher if the warning is still on screen. A reused tab protects unsaved edits. If Retry cannot reach the previous session, choose **Review edits** and copy any work you need before explicitly discarding changes and reloading. An unresolved display marker takes priority. Verify the original sleep state and geometry before any manual intervention. If only one generation can be validated, preserve both files and use the Mac pilot’s **File → Recover Desk Folder** on a private folder copy. Never replace either slot with a guess. A reader folder may include private records in plain text.

On a model nobody has tried, first verify the target interpreter, module, trusted command paths, filesystem behavior, page grant exchange, actual foreground app, ordinary and fullscreen geometry, native keyboard, both rotations and display cleanup. Exit normally, verify the original display settings and keep the original installation and the test records separate. Never roll a newer store back to incompatible software.
