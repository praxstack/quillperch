# Quillperch on the Mac

The Mac app is the same study desk in a window. It works offline and needs no account. Paired with a Kindle, it keeps one desk on both. It runs a bundled Go helper and shows the desk in its own WebKit window. The first, browser version keeps separate records.

## Open the Mac app

Open the disk image in Finder and drag **Quillperch** onto **Applications**. Eject the image, then open the copy in Applications. Search for **Quillperch** next time. Look for the cream bird perched on a gold quill. If a previous copy exists, back up your desk and quit before replacing the app. The app was called **Pixel Companion Pilot** before version 0.25. Quit that copy and move it to the Trash before you open this one, because both use the same desk. Your desk, calendar choice and Kindle pairing carry over.

The app opens in the **Kindle layout**. It shows the reader's own page and styles at 600 by 800, scaled to the window. **View → Wide Layout** (Command-2) puts the clock and companion beside your priorities. **View → Kindle Layout** (Command-1) returns. The layout is remembered on this Mac only. Every other choice belongs to the desk and is the same in both layouts.

The View menu also sets the view (Option-Command-1 to 6) and the rotation (Option-Command with the Up, Left or Right arrow). In the Kindle layout a rotation turns the drawn device, so text stays upright for you. Turn off **Turn Preview Upright** to see the page as it sits on the screen of an upright reader. **Small Window on Top** keeps a small Kindle layout above other apps. Turn it off to return to the earlier layout and size. In the wide layout, Left and Right choose the side of the clock. The wide layout shows seconds during a focus block. Select **Themes** to change the companion or turn off daily changes.

## Check an update before replacing the app

1. In the installed app choose **File → Back Up Desk** for each desk you want to keep. Wait for verification. Quit and keep a copy of the app with its matching backup outside Applications.
2. Open the new disk image in Finder. Open the app **inside the image** and choose **Check Backup**. If macOS blocks it, check the checksum, then open **System Settings > Privacy & Security**, scroll to **Security** and choose **Open Anyway**. You can also keep the installed version. The review window shows the candidate version and quits after the check. It never opens your working desk.
3. Select the JSON backup. Compare the export time and counts. The app checks the checksum, restores into a private temporary folder, reopens it, compares the contents and removes that copy. A pass covers only the selected export. Repeat for each desk. Make a fresh backup if you edited anything since export. Browser exports lack a checksum and use **Restore as New Desk** instead.
4. After the checks pass, copy the new app to Applications. Hold Option when opening it and choose **Restore a copy** to try the new version on a separate desk. Verify your priorities, drafts and history there. Keep the original unchanged until satisfied.

For rollback, quit, keep any newer work separately and return the prior app to Applications. Hold Option at launch and restore **its matching earlier backup** into a separate desk. Never open a newer desk with an older helper. Later edits are absent from the earlier backup.

In an installed app, **File → Check Backup** tests a file against the version already running. It leaves the current window open.

## Open at login

In the installed app, choose **Quillperch → Open at Login**. The menu shows the current macOS setting. Choose **Open at Login** in the confirmation window to enable it. The app can show private notes when your account opens. Sync still starts paused. If you have multiple desks, the usual desk picker appears.

If the menu shows **Needs Approval**, choose **Open Login Items** and review the request in System Settings. You can also remove the pending request. To disable startup, choose **Open at Login (On) → Turn Off**. Check the menu again after upgrading. Disable startup before removing the app.

This control requires macOS 13 or later and an app opened from Applications. It only starts the Mac desk. It does not start a separate sync server or launch the Kindle. Use **About Quillperch** to check the installed version.

## Show iCloud and Gmail calendars

The desk can show events from any calendar that macOS syncs: iCloud, several Google accounts, Exchange and others. You sign in to macOS, never to Quillperch.

**Add iCloud**

1. Open **System Settings** and sign in to your Apple Account.
2. Open **iCloud → See All** and turn on **Calendars**.

**Add one or more Gmail accounts**

1. Open **System Settings → Internet Accounts → Add Account → Google**.
2. Sign in and turn on **Calendars**.
3. Repeat for each Gmail address. They all stay on together.

Open the Calendar app once to check that your events have arrived. Then choose what to show:

1. In Quillperch, open the app menu and choose **Calendars…**. **Add account…** in that window opens Internet Accounts for you.
2. Choose **Allow calendar access…** and allow full access. macOS has no read-only choice. Quillperch never changes your calendars.
3. Tick the calendars you want. Nothing is ticked at first. If two accounts share a name, they are numbered.

Ticked calendars appear on the desk’s Calendar page for the next 14 days, up to 300 events. The next event appears on the home screen. Declined and cancelled events are left out. Add and remove your own desk events on the same page as before.

The titles, times, calendar names and account names of ticked calendars are copied to your paired Kindle, where they are stored unencrypted. Notes, places and guests are never copied. Untick a calendar to remove its events from the desk at once and from the Kindle at its next sync. Turning off calendar access removes them all in the same way, the next time the open app checks or when it next starts.

The app updates the copy when a calendar changes, every five minutes and at midnight, while it is open. When the Mac is asleep, the Kindle keeps showing the last copy. After 24 hours it shows when that copy was last updated.

If a calendar loses its tick, macOS has probably rebuilt that account. Tick it again. If access is off, open **System Settings → Privacy & Security → Calendars**.

## After an update: the Keychain question

Calendar links and the keys for Todoist and Notion are kept in your Mac's Keychain. This free app has no paid Apple signature, so macOS can see each new version as a different program. After an update it may ask for your login password so that **desk-server** can use **org.pixelcompanion.offline-pilot.connect**. Both names belong to Quillperch. Choose **Always Allow**, once for each saved link or key. After **Deny**, that link or key cannot be read and stops updating.

## Back up to a second Mac

This optional connection works between two Macs on the same trusted private network. A single Mac works offline. The Kindle still needs a verified private location for its key. Use the USB steps below for a reader folder.

1. On the Mac with your desk, open **Connections → Connect This Desk to a Mac**. On the other Mac, choose **Connections → Share from This Mac**. Create the identity on each side. This starts no sharing.
2. On both sides choose **Export my card**. Exchange only the exported `.pem` cards using a trusted drive. Leave the private identity folders on their own Macs.
3. Import the opposite card on each Mac. Compare **all 16 groups** with the fingerprint on the other screen. Cancel if any character differs. Each side needs its own confirmation.
4. On the sharing Mac choose **Continue**, pick Wi-Fi or Ethernet and check only the options you want. All three start off. Choose **Start sharing**. Verify **Sharing** and the selected options in Connections. If macOS asks for Calendar access, the app leaves sharing off. After responding, reopen **Share from This Mac** and confirm your choices.
5. On the desk Mac choose **Continue**, select its connection and reopen the app. Choose **Saved here → Manual → Sync now** to read the approved sources once. Automatic mode checks while the desk is visible. For backups, select **Enable backups → Allow backup** before syncing. Make at least one saved edit first. Each restart begins paused with backup consent off.
6. Use **Connections → Show Received Backups** on the sharing Mac. Inspect a file with **File → Restore as New Desk**. Keep the original until you have checked a separate restored copy.

### Change Wi-Fi or Ethernet

If the same adapter gets a new IP address, leave it selected. Bonjour looks for the paired Mac again when sync runs. No router reservation is needed for this two-Mac connection.

To switch adapters, choose **Saved here → Paused** on the sending desk. Open **Connections → Change Sender Network → Choose network**. Select a connected adapter on a trusted private network and save. Pairing and backup choices stay intact. Choose **Manual → Sync now** to check once, or choose **Automatic**. If the sharing Mac also changed adapters, stop sharing there and start again on the new adapter.

If the adapter is missing, reconnect it or choose another. You can keep using the desk offline while sync is paused. A change of Wi-Fi network can leave the same adapter selected. Pause before joining an untrusted network.

### What the sharing Mac allows

If **Saved here** says backups are off on the other Mac, your latest changes stay local. To accept new copies on that Mac, choose **Connections → Stop Sharing**, then **Share from This Mac**. Select **Accept private desk backups** along with any sources you want to keep sharing. Start sharing again. In Manual mode, tap **Sync now** on the sending desk. In Automatic mode, keep it visible until the revision is verified.

Use version 0.21 or later on both Macs for this check. A newer sender keeps backups local when the other Mac cannot report its settings. Earlier verified copies remain on disk.

- **Accept private desk backups** saves unencrypted files with notes, drafts, study history and any daylight coordinates. Leave it unchecked for a feeds-only connection.
- **Share Calendar busy times** uses macOS 14 or later. macOS requires full Calendar access to read events. The app reads all available calendars and sends merged time ranges from now through tomorrow, without titles, attendees or notes. It excludes all-day, canceled, free and declined events. It never writes to Calendar. This option is separate from the calendars you tick under **Calendars…**.
- **Share desktop timer** reads the running desktop app’s current alarm file. Only the timer state, focus or break type, time left and observation time are sent. Missing or expired alarms cannot earn study credit. A paused alarm can appear idle. The separate browser companion requires the [developer adapter](../docs/SYNC.md).

If the sharing Mac stays in Waiting, check local network permission, the selected connection and whether the network allows Bonjour. The interface can stay the same across Wi-Fi networks. Choose **Stop Sharing** before switching networks and wait for **Sharing off**. Quitting also closes the listener. Earlier backups remain on disk. **Revoke a Connection** retires a local identity. Retire both identities before exchanging new cards.

**Backup pending** means your latest saved edit still needs confirmation. In Manual mode choose **Sync now**. In Paused mode choose a sync mode first. After restarting, allow backups again to check the last confirmation. **Mac copy verified** records that the Mac accepted that revision. It cannot tell you whether the file was later removed.

## Transfer a reader desk without Wi-Fi

These File menu actions work with the Mac app. The hosted browser desk has a separate JSON export. A reader folder and its JSON backup contain private unencrypted data. A backup file holds its own copy of each picture you added, so it restores them on any Mac and in a reader copy. The app tells you if a listed picture could not be included. Backups received from a linked Mac hold the desk without pictures. Older versions of the app cannot open a backup with pictures.

**Starting fresh?** Choose **File → Create Empty Reader Copy**. Select a private folder on this Mac outside any desk, then choose **Create Empty Copy**. The new folder starts with four blank priorities, the Pixel cat, Combined clock, 12-hour time, Portrait, Start small and a stopped 25-minute timer. The app checks both files and reopens the desk to verify it. Select **Show in Finder** to locate it. This action does not copy Mac records or install reader software.

**Keeping earlier work?** If the reader reports a missing folder, first check storage and locate the last good copy. An empty desk cannot recover missing records.

1. Exit the reader desk. Copy its entire `desk` folder to a private location on your Mac over USB. Preserve the original. Choose **File → Back Up Reader Folder**, select the copy containing `state.A` and `state.B`, then choose a destination outside that folder. This backs up the selected folder independently of your open Mac desk.
2. To inspect the backup, choose **File → Create Reader Copy from Backup**. Check the day, counts and timer before continuing. Cancel if they look wrong. Choose a private destination or USB drive outside any desk. The app creates a uniquely named **Reader Copy** folder, reopens the restored data and checks it against the approved file. Safely eject the drive.
3. Keep the verified copy separate. The app leaves the installed desk and launcher alone. If verification fails, keep the originals and retry on a private local drive. Use **Recover Desk Folder** only on a copy of a damaged desk.

Creating a reader copy does not install anything on the Kindle.

## Upgrading a calendar from 0.11 or earlier

Before upgrading, use **File → Back Up Desk** and keep the old app with its backup. Version 0.12 gives identical calendar entries distinct identities when you first add or remove an event. Earlier apps cannot read that updated calendar. Restore an older backup as a separate desk if you need to roll back, and preserve the newer one.

## Upgrading from 0.5 or earlier

Before opening a personal desk, make a verified export in the previous app. Quit and preserve a separate private copy of the whole support folder. Version 0.6 reads previous snapshots and adds the capture time used to reproduce backup bytes. A desk from an earlier version becomes eligible for transport after a saved change. The first accepted edit stores a receipt history with the desk. Older apps cannot read the upgraded format. For rollback, keep the newer data intact and use the saved original folder with its matching app.

## Try it out

1. Open **Quillperch** in Applications. The app is ad-hoc signed for local development. It has no Developer ID or notarization. If macOS blocks it, check the checksum, then open **System Settings > Privacy & Security**, scroll to **Security** and choose **Open Anyway**, or build it from source on your own Mac. Do not turn off Gatekeeper.
2. On first use, choose **Start a new desk** to make a separate empty desk. Cancel leaves existing records alone. If you expected to see existing records, cancel and verify the data location.
3. Tap a priority to edit it. Use **Faces** to pick a clock and rotate either way. Use **Faces → Portrait** to return. Study controls, review cards, manually entered events, past reflections and tomorrow’s plan work locally. Mac feeds require enrollment. Weather is disabled. For offline sunrise and sunset, choose **Faces → Set location**, enter the city’s latitude and longitude, check the preview and select **Use location**. Use negative numbers for south and west. Times follow your desk’s time zone. Rounded coordinates are included in exports and linked backups. **Change location → Remove location** clears the current preference. Older backups keep their copies.
4. **Saved here** means the local helper acknowledged the current snapshot. Drafts are separate from confirmed entries. **Save plan** commits a reflection and the next day’s priorities. After an interrupted save, keep the window open and use **Retry**. Do not overwrite a reported conflict.
5. Close the window to hide it. The desk keeps syncing, and the Dock icon brings the window back. Use **Exit desk** or **Quit Quillperch** to stop. The app waits for pending saves and stops the helper. Check for an unsaved warning before quitting. On relaunch the desk opens from disk. Opening the app never registers it for login automatically.

## If another window takes over

**Unsaved** means the change has no confirmed receipt. If a response was lost, **Retry** sends the same request. An exact retry returns its earlier receipt without repeating the edit. Later changes wait in memory until confirmation. A forced quit can lose unconfirmed work.

If editing moved to a different window, use **Review edits** to see your unsaved text. Copy what you need and finish work in that other window first. **Keep this tab open** preserves your input. **Reload saved desk** asks for confirmation before discarding your local edits and taking over editing. There is no automatic merge.

## If the desk cannot open

On the Kindle, a power cut during a save can leave one of the two saved copies unreadable. The desk then opens from the whole copy, keeps the damaged file in the desk folder as `damaged-state.A-…` or `damaged-state.B-…`, and says so once. Only the last change before the cut can be missing. With neither copy whole, and always on the Mac, the desk stays closed and the steps below apply.

The read-only recovery screen never starts an empty replacement. **One copy is readable** gives the generation that passed validation. Recent changes may be missing. If neither file can be verified, preserve the folder and use a separate verified backup. **Exit desk** closes the recovery screen.

1. Keep the original folder untouched and copy the entire folder to a private location. If your Mac app desk is damaged, keep its recovery window open. You can still use the File menu.
2. Choose **File → Recover Desk Folder…** and select the copied folder containing the remaining saved version. Select a different private folder for the unencrypted JSON export. The helper refuses healthy stores, unreadable candidates, existing output files and destinations inside the source folder.
3. After verification, choose **File → Restore as New Desk…**. Review counts, the saved day and timer policy before creating a separate desk. Reopen the app and select the restored copy. Check its contents before relying on it.

The recovery export does not merge competing copies. An unresolved display warning on a reader requires checking sleep and browser settings separately.

## After midnight or a clock correction

When the day changes, any unfinished priority stays separate from the new day’s task. Tap the row marked **Draft** to compare the two. **Keep both** leaves them unchanged. **Use draft today** opens the old text in the editor. Press Save to replace the new task. **Discard old draft** removes just that draft. An earlier reflection can be saved as a note without changing the next plan.

**Check clock** pauses a running timer and defers the day change. No extra study time is recorded. After correcting the Mac clock, choose **Recheck**. If you intentionally advanced the date or returned after several days, check the displayed date before accepting it. Resume a paused timer manually.

If your saved day is incorrectly in the future, keep the original. Back up the desk, check the Mac clock and restore that file. **Create corrected copy** starts a separate desk on the displayed Mac date with daily marks and count reset. Dated notes, future plans, card deadlines and past totals keep their dates, so review them individually.

## Back up and restore

Choose **File → Back Up Desk** (⌘S) after the desk says **Saved here**. Choose a private folder, preferably on a separate drive. The app creates a new, unencrypted JSON file and verifies the result. It includes drafts, notes and manually entered events. Keep it out of public repositories and bug reports.

Choose **File → Restore as New Desk** (⌘O) or **Restore a copy** at first launch. Select a desk backup or a supported JSON file from the hosted recovery page. Do not open an old network address unless you have verified the original host and preserved any open drafts.

- Compare the saved date, number of priorities, journal entries, personal cards, events, drafts and study minutes before confirming. A backup checksum detects accidental changes. A browser export has no original checksum. Restore files only from a trusted source.
- The restore creates a separate directory. A running local timer pauses with its remaining time at backup. An expired timer adds no credit. For an active browser timer whose clock cannot be verified, the preview warns that the full preset will be ready for a manual restart. No alarms start.
- The current window stays on the original desk. Reopen the app and choose the dated restored copy. Verify your actual entries and plan there. A due plan may be promoted when the restored desk opens. To roll back, reopen and select the original. Hold Option at launch to show the picker when only the original exists.

## Data and rollback

The private directory is `~/Library/Application Support/Pixel Companion Pilot/desk`. Restored copies are siblings named **Restored** with a timestamp and a short random suffix. The two local generations are unencrypted. They are on the same disk and do not constitute an independent backup. Quit first and preserve the whole folder before any upgrade. If validation fails, keep both files intact. Do not replace one with an older file. For removal, quit and move only the app to Trash. The data remains in the support folder.

The existing Mac service uses port 8787. The app binds only IPv4 loopback on 8788. A conflicting program stops launch. The parent passes a single-use launch grant through a private pipe to a nonpersistent web view. The helper shuts down when the parent pipe closes. No credentials belong in shell arguments, reports or source.

## Build and check

From the project root on a Mac with Python 3.11+, Go 1.23+, Xcode Command Line Tools, choose a new output folder and run the following.

```sh
python3 mac/build.py /tmp/pixel-pilot-build --dmg
```

Both executables target macOS 13.0 on the build Mac’s architecture. The build checks both deployment targets. Calendar sharing needs macOS 14 or later. Older systems still need runtime verification.

The build creates a host-architecture app, signs it locally, checks the signature and runs a hidden native WebKit smoke test in a temporary folder. The test edits a synthetic priority, rotates, reloads, exports, restores to a new directory, verifies its totals and requests a normal window close. The build then generates and verifies the disk image. The build also damages one slot of a temporary restored copy, checks a separate recovery export and runs a second native launch into read-only recovery. Tests use a temporary loopback port, so they can run alongside a personal desk. The smoke arguments are `--smoke-test` and `--smoke-recovery`. It never loads your regular pilot data.

## Limits

The current native build has been exercised on Apple silicon. A Mac app cannot establish support for a Kindle browser, physical keyboard, display lease or flash durability. Automatic migration and bidirectional editing remain open. The optional connection has been exercised with local test sources. Real reader key isolation and physical LAN behavior remain unverified. The hosted version remains available separately.

## Share one desk with a Kindle

A paired Mac and Kindle keep the same desk while both are open. A change on one shows on the other without a tap. Each works alone and catches up later. Half-typed text stays on its own device.

On the Mac, choose **Pair a Kindle…** from the Quillperch menu. On the Kindle, tap the sync button, then **Pair a Mac**, and type the code. Both must be on the same Wi-Fi. macOS may ask whether the app can accept incoming connections. Allow it. The code works once and ends after 5 minutes or three wrong tries. Closing the window ends it too.

A device that is already paired keeps its pairing until you unpair it. The Mac window offers **Unpair…** and the Kindle's sync page has **Unpair this Kindle**. Unpair on both. Both desks keep their contents.

### Pair over SSH

You need SSH access to a Kindle that already runs the offline desk. Close both desks, then run this from the project folder. Add `-p`, `-i` or `-o` for your SSH settings.

```sh
python3 mac/pair_reader.py pair root@KINDLE
```

Each device creates its own key and only public certificates cross the connection. Open both desks when it finishes.

- `status` compares the fingerprints on both sides.
- `addresses` sends the Mac's current addresses, for use after a move to another network. The Kindle also learns new addresses by itself while connected.
- `unpair` removes the keys on both sides. Both desks keep their contents.

Each device first keeps a copy of its own desk beside its key: `Sync` in the desk's support folder on the Mac, `/var/local/pixel-companion` on the Kindle. The files are called `before-*.json` and are never removed. To undo the first meeting, unpair and restore each file as a new desk.

Certificates last one year. Unpair and pair again when **Pair again** appears. The first meeting of two different desks joins them. Where both set the same thing, the Kindle's choice wins, both texts of a note are kept and a priority that lost is offered on both.
