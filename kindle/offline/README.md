# The desk helper

One Go program holds the desk page and is the only writer of the saved desk. The [Mac app](../../mac/README.md) and the [Kindle launcher](../reader/README.md) both run it. These notes are for people who change it.

## Boundaries

- The builder explicitly copies static resources and Go source into a temporary module with external module fetching disabled. Go embeds the resulting files into a single binary. No server directory or network asset download is needed.
- Only the private launcher receives the short-lived URL through a pipe. The browser removes the fragment and exchanges the one-use grant for an HttpOnly session and an in-memory write token. Requests require the expected host and origin. Loopback is local to the machine. Use a dedicated WebKit session and a trusted local account.
- The helper is the single durable writer. The browser reads its current view and sends explicit ordered edits through `POST /v2/commands`. A transaction may contain linked operations such as setting a priority, clearing its checkbox and removing the draft. The helper validates the candidate before committing it with a receipt through the [two-file store](../internal/store/store.go). The old whole-document save endpoint is disabled.
- Exact retries within the last 64 accepted commands return the original receipt. The command ID includes a random document prefix and decimal sequence. A changed body under the same ID, skipped sequence, evicted replay or wrong base revision fails. A no-op consumes a sequence and generation without changing the content revision. A reopened document rotates editing permission. On conflict, **Review edits** shows queued text locally. Reloading requires a separate discard confirmation.
- Old snapshots remain readable. The first accepted edit stores local store and lineage IDs, revision, sequence and receipts inside the checksummed payload. Export excludes this metadata. A restored copy gets a new identity at its first edit. Preserve a backup and the original directory before upgrading. Older versions cannot read the new records.
- A failed rename or final directory sync freezes the writer. Recovery rechecks both generations under the storage lock and syncs the directory before accepting the exact proposed record or allowing a retry against the original. A conflicting result or damaged pair stays frozen.
- The UI keeps form drafts separate from confirmed entries. Within 150 ms of the first input the page requests a small local write to `pending-drafts.json`. More keys do not delay it. The ordinary save follows after 250 ms of quiet or on focus loss, submit, hiding the page or ordinary exit. On restart the page recovers pending text into the editors. A sudden exit before the write finishes can still lose the last keystrokes. Earlier priority and reflection drafts require an explicit choice before applying them to a new plan.
- In **Reflect & plan**, the reflection and four tomorrow fields refresh independently. A saved draft remembers its starting text and priorities on this device. If both desks change a slot, the newer edit to that slot wins, even across midnight. **See it** offers the displaced words. Older drafts without starting priorities keep all four entries, including clears. Changes to today affect only untouched defaults for tomorrow. Reflections keep both texts together where they fit. **Do not show again** dismisses only entries you saw and the helper acknowledged. Failed dismissals remain available from Sync.
- A queued check mark for a renamed task goes to **Review edits**. Removing a picture or personal quote leaves a newer selection alone. Sync ignores outdated panel replies after **Sync now**.
- Pausing a mirrored timer keeps its block ID even in the first second. A new preset clears the full-screen completion label. Clock and Analogue update when the displayed personal quote changes.
- The helper starts from the host clock. When offsets match at launch it uses local time-zone rules for day boundaries and the focus deadline. If the two offsets differ, the initial helper offset remains fixed. After a gap the page asks the helper to compare wall time with elapsed time including sleep. A discrepancy above 60 seconds, or above two seconds across a day boundary, pauses the timer and requires a clock check. A saved day more than one day ahead of the clock also triggers the check. After more than one day away the page only asks whether to start today. The stored timestamp is sampled on changes, so this cannot detect every correction while powered off. [How devices connect](../../docs/SYNC.md) describes shared feeds and backups.

## Desk size and save timing

Seven iterations on an Apple M4 with Go 1.27.5. Each day has a 400 character ASCII reflection, four priorities and six 25 minute sessions. The desk retains today's priorities and count plus earlier notes and minute totals. First view measures the helper reading, validating and encoding a saved desk for the first draw. It excludes browser layout and screen refresh. Save includes the normal command and durable commit. The small write saves one priority draft separately.

| Years | Desk bytes | First view (ms) | Save (ms) | Small write (ms) |
| --- | ---: | ---: | ---: | ---: |
| 1 | 158,408 | 2.22 | 23.54 | 9.85 |
| 5 | 791,021 | 8.02 | 54.85 | 10.14 |
| 10 | 1,581,679 | 15.52 | 101.33 | 10.64 |

At 1,500 characters per day the same ten years take 5,598,879 bytes, over the 4 MiB limit for edits and transfer preparation. The standalone field validator accepts that example. Storage and the 500 ms typing target still need to be measured on the Kindle.

## Old years

Notes and focus minutes are never deleted, so a desk grows until it reaches the 4 MiB limit and refuses every edit. Once it passes 3 MiB, the helper moves whole years out, oldest first, until it is under 2 MiB. This year and the one before always stay. A desk with short notes may never get there.

- Each year is one file, `archive/<year>.json` beside the desk, with a checksum. It is written, synced and read back before the desk lets go of those days. If anything fails, the desk stays as it was. A power cut in between leaves the days in both places, and the next pass joins them.
- The shared field `archived` is the last day that moved. Both devices keep days up to it out of the desk, and each puts what it still had in its own archive. Where two notes for a day differ, both texts are kept.
- A paired desk waits until the other device has said, in this session, that it understands the field. A trimmed desk is never sent to an older version. Sync then says that an update is needed. An older version of this program cannot open a trimmed desk either.
- A damaged year is renamed to `damaged-<year>-<time>.json` when new days arrive for it, and never written over. Until then, a desk backup fails and names no partial result.
- Replacing an archived day with `pixel note set` adds the new text to the old one when the devices next join it.

**Reading.** The evening page has a button for each old year under the past notes. `pixel archive list`, `pixel archive show 2024` and `pixel note show 2024-03-05` read them too.

**Backups.** A desk backup file holds the archive as well (format 3), and restoring brings it back. Two copies hold the desk alone: the backups that a second Mac receives, and the copy made before two devices first meet. Export a desk backup to keep everything in one file. An archive folder that cannot be read stops a backup.

**Sync.** The files travel beside the desk, as pictures do. After a round the Kindle compares the years on both devices and joins each one that differs, so a device that is paired later, or that lost a file, gets them too. Joining only adds. If it fails, the desk still syncs, and the Kindle tries the files again a minute later.

## File transfers

The [native interface](../../mac/Recovery.swift) invokes a separate helper process for each file operation. There is no HTTP file endpoint. Export reads an acknowledged generation. Import validates the source structure and bounded fields, then previews counts without returning journal contents. The preview digest is compared again immediately before creating a new directory. Restoration reopens and compares the stored payload. Originals are never edited. The portable format includes a checksum of the record and capture time. This is an integrity check for accidental corruption, with no encryption or proof of authorship.

The hosted adapter drops pending disconnect state and transient forecasts, retains valid dated daylight, keeps existing theme choices and rejects unknown fields. Manifest v1 in desk.js permanently assigns the seven original questions IDs 0 through 6. Personal cards use 7 plus their original append position. Personal records can only be appended. Never reuse those IDs or derive a key from the visible order. Existing review times remain epoch milliseconds under the historical field name due. Unknown legacy schemas require separate review. The user explicitly approves the timer policy and the creation of a separate desk. No prior browser session or Mac credentials are imported.

## Verification

```sh
node --test test_page_races.js test_power.js
(cd kindle && go test ./offline -run TestFullDecadeExceedsEditLimit -bench BenchmarkStudyDesk -benchmem -benchtime=7x)
(cd kindle && SYNC_ROUNDS=10000 go test -timeout 40m -count=1 -v ./offline -run '^Test(SyncSoak|PlanSlotProperties)$')
(cd kindle && go vet ./... && go test -race ./...)
uv run --with playwright==1.66.0 python test_offline.py
uv run --with playwright==1.66.0 python test_commands.py
uv run --with playwright==1.66.0 python test_transfer.py
uv run --with playwright==1.66.0 python test_rollover.py
uv run --with playwright==1.66.0 python test_watchdog.py
uv run --with playwright==1.66.0 python test_desk_recovery.py
python3 kindle/offline/build.py --arm /tmp/pixel-arm-pilot
```

The browser test uses a temporary directory, removes the first profile, kills the helper after an acknowledged save, and opens a new process and profile. It also exercises the full layout matrix, a lost server reply, queued changes, a rejected grant replay, draft persistence and Exit. Run it separately from the loopback probe and the Mac app because all use the same fixed port. The ARM build is a cross-compilation check only. The ordinary helper has no display privileges enabled. The experimental supervised mode below can change the sleep override and browser geometry on a reader.

## Experimental display watchdog

The production architecture check restricts this mode to Linux ARM. It is disabled on the Mac and in normal launches. Do not use it on a reader before the browser and filesystem experiments pass. No launcher is installed by building the binary.

The launcher contract requires a private input pipe, a separate private output pipe for the one-use URL, a verified sibling panel executable and an exclusive desk directory. Only a supervised helper can request the display watchdog. The helper starts a separate process group and holds the only write end of its heartbeat pipe. Closing the launcher's input stream ends supervision. Killing the helper closes the watchdog pipe directly.

After drawing, a visible page sends a display heartbeat every eight seconds. A reload rotates the display and editing tokens. The display token permits only renewal and Exit, and a reload cannot reset the expiry deadline. The watchdog checks foreground and power every ten seconds. It leaves any existing sleep override and the configured sleep interval unchanged. At 15 percent or less on battery, it releases its own override and keeps the desk open. The 24 second heartbeat deadline pauses during sleep and starts again on wake.

If cleanup fails, preserve **display.pending** and the desk directory. Stop launching. Check the original override, current owner and browser geometry before any manual correction. The marker records the initial value, not proof of current ownership. A new session cannot claim that directory while the marker remains. The watchdog retries restoration up to three times with readback and tries to leave fullscreen even after a failed entry. An interrupted watchdog itself or total power loss may still require manual recovery. The [experimental reader launcher](../reader/README.md) requests a recovery screen if this marker remains at startup.

On a supervised display, **Exit desk** waits for the watchdog to finish before showing **Desk closed**. A failed cleanup, lost response or unconfirmed result after 26 seconds shows **Check sleep settings**. Return to the reader menu and verify normal sleep behavior and browser size before another session. The screen can stay awake if cleanup fails. Do not delete a recovery marker to dismiss this warning. An unexpected shutdown can prevent any message from reaching the page. Physical launcher verification remains open.

The [process test](../../test_watchdog.py) builds an isolated copy with a desktop target and substitutes three local command fixtures. It never calls a real reader. The [Go tests](watch_test.go) exercise the power policy, failed readbacks, permission separation and expiry boundary. Neither proves the hardware behavior of the panel or the reader's filesystem.


## Read-only startup

With supervised recovery enabled, an unreadable store produces an exit-only session. It receives a reason and, if possible, a validated generation number. The web server gives that session no saved content, write token or display lease. It never starts the watchdog. Without the recovery option, the helper still fails closed on startup errors. A request to create a desk never replaces existing data.

The [Mac recovery workflow](../../mac/README.md) can export a validated surviving generation into a new private file. The operation is local to the helper and has no browser endpoint. A read-only candidate is never selected automatically for editing. Preserve all original files in case a newer compatible reader can recover more.


## Calendar compatibility

A legacy agenda keeps its original bytes until the first event edit. That transaction assigns distinct IDs in the original stored order and includes the requested addition or removal. A rejected edit leaves the original list intact. New events have separate local IDs even when their titles and times match. Sorting only affects presentation. The helper rejects duplicate IDs, partial conversion and removals that do not match the saved record.

After editing the calendar with 0.12, earlier helpers cannot read the new event records. Keep a verified backup with its matching earlier app for rollback. Preserve newer work separately. Never overwrite a current desk with an older copy.

## Remaining protocol limits

The browser proposes timer deadlines, review dates and the desk day. From 0.13 the helper checks the device date, elapsed time, deadline and credit date before committing. It blocks future samples, starts delayed by more than a minute, and multiple timer transitions in one batch. A rejected batch adds no study credit. If you see **Check clock** beside **Unsaved**, open **Review edits** and copy any drafts before reloading. Confirm the system date and time zone. A change while the helper was stopped can still look like genuine elapsed time. Physical reader testing across restarts remains open.

The session bootstrap still uses same-origin POST for a fresh view. The acknowledgement carries identifiers and revision counters. Reload reads the authoritative state. The pending client queue is volatile.

## Offline daylight

Open **Faces → Set location**. Enter approximate city coordinates in degrees, with negative values for south and west. Check the preview in the desk time zone before choosing **Use location**. The calculator needs no network request or GPS permission. It uses the [NOAA fractional-year equations](https://gml.noaa.gov/grad/solcalc/solareqns.PDF) and the offset at each event. Estimates omit local terrain and altitude. Accuracy varies near the poles. A dash means no estimate for that event on this date.

The optional `solar` preference stores latitude and longitude in tenths of a degree. It travels with your desk, including exports and any enabled backup destination. Use **Change location → Remove location** to clear it from future saves. Earlier copies can retain it. Without a location the desk uses matching dates from imported daylight records if available. A desk with this preference requires 0.14 or later. Keep the prior app and matching backup together for rollback.
