# pixel, the command line tool

`pixel` controls the desk from the Mac. Desk edits go through the running Mac app, which syncs with the Kindle. The `kindle` commands use your trusted SSH connection directly. Codex, Claude Code and shell scripts can all use it. It never opens the desk files itself.

```
Codex, Claude Code, scripts  →  pixel  →  control.sock  →  Mac app  →  Kindle
```

## Install

```sh
python3 kindle/pixel/build.py /tmp/pixel
mkdir -p ~/.local/bin && mv /tmp/pixel ~/.local/bin/pixel
pixel open
pixel status
```

The build includes the offline Kindle programs. It needs Go and uses the pinned XGB module. If it is missing, the builder downloads it to a temporary folder. Set `GOPROXY=off` for a build using only cached files. The output file must not exist yet.

## Set up a Kindle

For just the Kindle, [copy by USB](../kindle/reader/README.md). The following commands are optional. To share with this Mac, open the Mac app once, return the Kindle to Home and use a trusted SSH connection. The tool tries your saved connection or `root@kindle.local`. If the Kindle has another name, use `pixel kindle connect` first.

```sh
pixel setup --dry-run
pixel setup
pixel doctor
```

The plan makes no changes. It reads the version on the Kindle and says which version this copy of `pixel` would install. Setup refuses to put an older version over a newer one unless you add `--downgrade`. It also refuses when the Kindle does not report its version, because a newer one may be there. `pixel doctor` exits with 4 when the program files on the Kindle are missing or incomplete. Exit the Kindle desk or welcome page before setup or uninstall. Setup checks the device and free space, backs up any existing program and desk under `pixel-backups` on the Kindle, checks the copy, installs the program and opens both desks. A repeat selects the newest version, checks the existing pairing and updates the addresses. A different pairing needs your attention. On a new Kindle, tap **Start a new desk** yourself. If a transfer stops, repeat setup.

`pixel doctor` shows the tool and reader versions, Kindle software version when available, pairing, last sync in seconds since 1970, battery percentage, free bytes and the last known problem. If the Kindle files are incomplete or too old to report, it asks you to copy them again without opening the desk. A zero time means no recorded sync. A reading of minus one means unavailable. `shipped` is false when the Kindle runs a build that this copy of `pixel` did not ship, such as a trial build with the same version. On the Kindle, tap the sync button and **Save report** for the reader details alone.

`pixel uninstall` removes the reader program and its previous versions. It keeps your saved desk, backups and pairing. To remove the desk too, run `pixel uninstall --delete-desk` and type `DELETE` when asked. Backups and the Mac desk stay. If both desk folders exist, both are kept. To stop sharing as well, use `pixel kindle unpair` before uninstalling.

## Examples

```console
$ pixel task set 1 Read chapter 3
  1 [ ] Read chapter 3
  2 [ ] (empty)
  3 [ ] (empty)
  4 [ ] (empty)

$ pixel timer start 25
Timer: running, 25 min focus, 25:00 left

$ pixel timer start 50
pixel: A 25 minute timer is already running.
Add --force to replace it. Its minutes so far are not counted.

$ pixel pet owl --json
{"ok":true,"pet":"owl","revision":9}

$ pixel task done 7 --json
{"error":{"code":"bad_input","message":"The priority number must be 1, 2, 3 or 4."},"ok":false}
```

More to try:

```sh
pixel show
pixel task done 1
pixel timer pause
pixel view clock
pixel quote add "One page is enough." --by "Me" --pick
pixel wallpaper add ~/Pictures/hills.heic --name Hills --show
pixel event add tomorrow 14:30 Study group
git log --oneline -5 | pixel note set - --append
pixel plan set "Revise graphs" "Past paper, question 2"
pixel card add "Algorithms" "What does a heap give you?" "The smallest item in O(1)."
pixel calendar today
pixel watch --json | while read -r change; do echo "$change"; done
```

## Commands

| Command | Notes |
| --- | --- |
| `status`, `show`, `watch`, `open`, `version` | `show --raw` prints the saved desk. `watch --once` stops after one change |
| `screenshot [file.png]` | Save the Mac desk page, even when the window is hidden |
| `kindle connect <user@host> [-o OPTION]... [-i IDENTITY]` | Check SSH and save the destination and options on this Mac |
| `kindle status [--json]` | Reachability, power, foreground app, desk, version, battery and pairing |
| `kindle screenshot [file.png] [--open]` | Save the Kindle screen on this Mac and optionally open the PNG |
| `kindle wake`, `kindle sleep` | Use the Kindle's own power controls. A passcode still has to be typed on the Kindle |
| `kindle open [--home]`, `kindle close` | Open the desk from Home or close it and check that sleep is restored |
| `kindle light` | Use `show` or a number from 0 to 24. The Kindle confirms the level |
| `awake` | Choose `auto` or `always` for the Kindle in the shared desk |
| `login` | Use `on`, `off` or `status` for the installed Mac app. Off by default |
| `pair --code [--replace]` | Show a code to type on the Kindle and wait. No SSH needed. `--replace` unpairs this Mac once a code can be shown |
| `kindle pair`, `kindle unpair` | Over SSH. Close both desks, change pairing, then reopen both |
| `task list`, `set <1-4> <text>`, `done`, `undone`, `clear` | Up to 56 characters |
| `next <1-4> <text>` | Set the next step for a priority, up to 80 characters |
| `focus 5` | Start five minutes of focus. The desk offers another 20 when it ends |
| `park <text\|->` | Save one line of up to 280 characters without changing the timer. Use `pixel park -` to read from standard input |
| `parked list`, `parked done <id>`, `parked move <id> <today\|tomorrow> [title]` | The thoughts you parked. `move` uses the first empty place and needs a title when the thought is longer than 56 characters |
| `now <1-4>` | Choose the priority that the Now view shows |
| `timer start [1-600] [--rest] [--force]`, `pause`, `resume`, `reset` | 5 is a break, and so is any length with `--rest`. With no length, `start` continues the selected timer |
| `view` | `desk`, `simple`, `clock`, `analogue`, `wallpaper`, `photo`, `now` |
| `theme` | `quiet`, `press`, `clean`, `pixel`, `auto`, `shelf`, `type`, `blueprint`, `botanical`, `month` |
| `face`, `format`, `rotate`, `pet`, `slot`, `dial`, `digits` | `pixel help <name>` lists the values |
| `daily <on\|off>` | Let the companion's look change through the day |
| `daylight <latitude> <longitude>`, `daylight off` | The place for sunrise and sunset on the Kindle, rounded to a tenth of a degree. Use `--` before a latitude below zero |
| `quote list`, `next`, `set`, `pick <id>`, `add <text>`, `remove <id>` | 200 of your own, 160 characters each |
| `wallpaper list`, `set <id\|none>`, `add <file>`, `remove <id>` | 24 of your own |
| `event list`, `add <date> <HH:MM> <title>`, `remove <id>` | Saved on the desk, separate from shared calendars |
| `note show [date]`, `note set <text>` | `--append` keeps the existing text. `-` reads stdin. 1500 characters. A day that left the desk is read from the archive |
| `archive list`, `archive show <year>` | Years that left the desk to keep it small, and the notes and focus minutes of one |
| `notes link <folder> [--daily <format>] [--inbox <file>] [--into-daily]` | Link a Markdown folder. The default inbox is `Inbox.md` |
| `notes status`, `notes unlink` | Check the folder now or stop using it |
| `notes weekly <on\|off>` | Keep a note each week of what you did. Off by default |
| `notes dismiss` | Hide current notices about other copies. The files stay in the folder |
| `notes pin <path>`, `notes unpin <path>` | Show or hide a note on the desk. Paths start in the linked folder |
| `plan show`, `plan set` | Replaces tomorrow's four priorities |
| `card list`, `card add <subject> <question> <answer>` | List your revision cards with IDs or add one |
| `card remove <id>`, `card remove --subject <subject>` | Remove one card or every card with that exact subject |
| `card import <file\|-> [--subject <subject>] [--dry-run]` | Read CSV, TSV or Anki notes in plain text. Use `-` for standard input |
| `card due`, `card review <id> [again\|hard\|good]` | Your own cards that are due, with their IDs. Without a grade, `review` shows the answer |
| `calendar status`, `calendar allow` | Check calendar access or ask macOS to enable it |
| `calendar list` | All calendars on this Mac by account, with shared calendars ticked |
| `calendar share <name or id>`, `calendar unshare <name or id>` | Tick or untick a calendar in the Mac app |
| `calendar show <calendar or title>`, `calendar hide <calendar or title>` | Choose what the home page shows. `desk` means events added on the desk. The calendar page keeps everything |
| `calendar today` | Today's events from the shared calendars |
| `managed` | Show [system rules](MANAGED.md) and file status, even with the app closed. Add `--json` for scripts. |
| `connect list`, `show <id>`, `check <id>` | Connectors and what each one reads, writes and shares |
| `connect add <id> [--name <name>] [--target <id>] [--folder <path>]`, `connect remove <id> [--target <id>]` | Connect or disconnect one. Give a token or private link on standard input, never as an argument |
| `connect pick <id> --target <item>` | Use an item that `connect show` lists, as a priority or a revision card |
| `sync` | Sync with the Kindle now |
| `kept list`, `kept done <name>` | Words that sync could not fit on the desk and kept for you |
| `pair remove` | Unpair this Mac without SSH. Unpair on the Kindle too |
| `backup [file.json]` | Save the desk, its pictures and old years, checked after writing. Never replaces a file |
| `restore <file.json> [--confirm <code>]` | Shows what is in a backup and its code. With the code, restores it as a separate desk. On a Mac you then choose that desk in the app. On Linux and Windows it takes the place of the present desk, which stays beside it. At the next sync the priorities and look of a paired Kindle win over the backup's, so unpair first to keep the backup as it is |
| `mcp` | MCP server, below |

### Revision cards

```sh
pixel card import cards.csv --dry-run
pixel card import cards.csv
printf 'What is 3 squared?\t9\n' | pixel card import - --subject Maths
pixel card list
pixel card remove --subject Maths
```

Give each CSV or TSV row a question and answer, or put the subject first.
The default subject is `My revision`. An optional header can name the columns
in any order. Keep the same number of columns throughout. Use double quotes
around fields containing a separator, a line break or a double quote. Write
each double quote inside the field twice.

```csv
subject,question,answer
Maths,What is 2 cubed?,8
Geography,"Which city is in Peru, Lima or Quito?",Lima
```

In Anki, choose **File > Export > Notes in Plain Text**. Keep the lines
beginning with `#`. The importer reads the separator, HTML setting, column
names and positions of the deck, note type, tags and GUID. It uses the deck
as the subject and the front and back as the question and answer. Without
those names it takes the first two fields left after the metadata. Use
`--subject` to override the subject on every row.

**Older Anki exports without headers** follow the same rules as plain CSV
and TSV. Tags such as `<img>` and text such as `[sound:bell.mp3]` stay literal.
To convert an older HTML export, add `#html:true` on a line at the top. If
the third column holds tags, add `#tags column:3` on its own line too.

Only `#html:true` turns simple HTML into plain text. Anki files with headers
also treat `[sound:...]` as audio. If a side combines words and media, the
importer keeps the words and reports the omitted media on that line.

**Import limits**

* Both files and standard input must be UTF-8 text, at most 8 MiB and
  100,000 data rows, including skips and repeats.
* One import can add up to 1,000 cards, including restorations.
* The desk can hold up to 2,000 personal cards after an import. Removed cards
  still count because they keep their place. Restoring one uses the same place.
* Imports leave 256 KiB of the 4 MiB desk free for daily writing. The size
  check includes existing desk contents and the space needed to encode each edit.

The tool checks the whole file against the current desk before the first save.
Broken quoting, inconsistent column counts, bad headers, invalid UTF-8 or an
import limit stop the whole import. The message gives the line and reason.
Use `--dry-run` to see the counts, warnings and skipped lines without saving.

The importer skips cloze notes, empty rows or fields, sides containing only
media and rows with a field over its limit. It never shortens a field to fit.
The limits in UTF-16 units are 60 for the subject, 180 for the question and
500 for the answer. Many emoji count as two units.

`pixel card list` shows each card's ID in text and JSON. Give `pixel card remove`
the full ID or a unique start of at least four characters. IDs follow the
words when sync moves a card. Identical copies have separate IDs. Removing
a card hides it from review. To remove a whole subject, use its exact name.

Import matches the subject, question and answer exactly after trimming the
fields. If any copy is still in review, the row counts as already there.
A repeat in the file points to its first line. If all copies were removed,
one comes back due now.

**If an import stops**, run it again with the same file and options. Each
save covers up to 64 edits. Earlier saves stand. The report counts only
confirmed additions. If the last reply was lost, that batch may already be
saved. The next run checks the desk again and adds only what remains.

With `--json`, the report includes `added`, `restored`, `already`, `skipped`,
`pending`, `dryRun` and a `rows` list with line numbers, outcomes, reasons and
warnings. `restored` is part of `added`. If a save is uncertain, `unconfirmed`
is the part of `pending` that may already be saved. On a dry run the counts
show what would happen.

### Markdown and Obsidian

Run `pixel notes link "$HOME/Study"` to use an existing folder. The Mac checks it
every ten seconds. By default the desk writes its own note in `Pixel` using
Obsidian’s date format. Put this line in your daily template to show it.

```text
![[Pixel/{{date:YYYY-MM-DD}}]]
```

Use `--into-daily` to put the block in your daily note instead. If another app
saves at the same moment, you could lose changes. Use
`--daily "Journal/YYYY/MM/YYYY-MM-DD"` to choose a path within the selected folder.
Keep the two Pixel comments around the daily block. Edit the four priorities
and checkboxes there. Use the desk to change your reflection and plan.

Open **Capture** to save a thought or read a pinned note. Park it uses the same list. Thoughts go
to the inbox when you link a folder. Keep the small comment below each inbox
entry so an interrupted save can resume. The Mac ticks each delivered thought.
The Mac remembers delivered thoughts even if you delete their inbox lines.
At 100 thoughts the oldest ticked one makes room for the next. Pin up to eight notes of 20 KB each.
Put `Q:: What bends light?` and `A:: A change in refractive index.` on adjacent
lines to add a revision card. The card stays when you unpin the note.

#### Weekly note

Run `pixel notes weekly on`, or use the button on the Obsidian page under
**Connectors**. The Mac keeps one note a week, such as `Pixel/Weekly/2026-W53.md`.
It lists the priorities you finished and the minutes you focused, day by day.
It never mentions a day without either, or a priority you left open. A week
with nothing done gets no note.

Write around the two Pixel comments as you like. If you change or delete the
part between them, the desk leaves that week alone from then on. Weeks before the
one you switch it on in are not written, unless the desk itself wrote last week's note. Linking another folder switches it off.
Switching it on again brings back a part you deleted this week, with what the desk
and your daily notes still know, but not one you changed. A priority that you wrote
and finished on a Kindle away from the Mac until after midnight is not listed. If you
tick or untick one on either device while they are apart over midnight, that day can
miss it or still show it. The same goes for one that you finish and replace in the
last seconds before the Mac app quits. Correct the note by hand and it stays as you wrote it.

### Kindle highlights

Run `pixel connect add highlights`. While the desk is open on a paired Kindle, the
Kindle looks once a minute whether `documents/My Clippings.txt` changed, and sends
it to the Mac if it did. While the Mac does not take highlights it asks every five minutes. Both sides need a version with this feature. Nothing on the Kindle
is changed.

With a folder linked, the Mac adds each new highlight and note to one file for
each book in `Pixel/Highlights`. It only ever adds. Edit, move or delete what is
there and it does not come back in that folder. A note you add to a highlight later on the
Kindle is added below the others.

`pixel connect show highlights` lists the newest 30 that can become revision
cards. Nothing becomes a card until you choose it:

```sh
pixel connect pick highlights --target <item>
```

A note you wrote on the Kindle becomes the question. Without one, the card shows
the first words and asks for the rest.

- The Kindle keeps a highlight in that file after you delete it from the book, so it still arrives.
- If you make a highlight longer after it arrived, the longer one is added below the first.
- After you connect, the first highlights can take up to five minutes to arrive.
- Books that limit copying leave some highlights out of the file.
- Only the newest 4 MB of the file are read.
- An AI tool you connected to the desk can read the list of offered cards.
- `pixel connect remove highlights` deletes the Mac's copy. Your notes and cards stay. So does a list of
  digests that keeps a deleted highlight from coming back. It holds no titles or words.

Every command takes `--json` and `--socket <path>`. `PIXEL_SOCKET` sets the socket too. Use full calendar IDs. Other IDs can be shortened to a unique start of four or more characters. Put `--` before text that starts with two dashes.

`wallpaper add` reads PNG, JPEG, GIF (first frame) and HEIC. It respects how the phone was held and dithers to the panel's 16 grays. The long side becomes 800, unless that leaves the short side under 600. Then the short side is 600 and the long side is cropped to 800. The page does the same. Files up to 64 MB and 64 megapixels work. Removing a wallpaper takes it off the list. The app deletes the stored file once nothing has named it for 30 days.

## Calendars

Run `pixel calendar status` to check access without prompting. If access is off, run `pixel calendar allow`. Quillperch asks macOS for full calendar access or opens **System Settings → Privacy & Security → Calendars** if permission was refused. Only you can grant access. Check status again after making your choice.

```console
$ pixel calendar list
Google (1)
  [ ] Study  A21B
Google (2)
  [x] Study  B304
iCloud
  [ ] Home  C245

$ pixel calendar share "Google (1)/Study"
Shared Google (1)/Study
$ pixel calendar unshare B304
Stopped sharing Google (2)/Study
$ pixel calendar share Home
Shared iCloud/Home
```

Use the exact displayed name, `account/name`, or full calendar ID. When a name appears twice, use the account or ID. The choices are the same ones in **Calendars…**. A tick shares event titles and times with the desk and paired Kindle. Unticking removes them on the next refresh and sync. An open desk hears of a new calendar copy at once. A forbidden session clears copied titles immediately. The account list stays on the Mac.

## Pictures and Kindle control

```sh
pixel screenshot
pixel kindle connect root@kindle.local -i ~/.ssh/kindle -o IdentitiesOnly=yes
pixel kindle status --json
pixel kindle open
pixel kindle screenshot study.png --open
pixel kindle close
```

Both picture commands print the saved path. Omit the filename for a dated PNG in `~/Pictures/Quillperch` (folder 0700, files 0600). Choose a new filename to avoid overwriting a picture. The Mac app's **File** menu offers **Save Desk Picture…** and **Save Kindle Screenshot…** and opens the result. The Mac picture comes from WebKit through the private socket. It needs no Screen Recording permission.

To send a picture from the Kindle itself, tap **Mac connected** and then **Send a picture to the Mac**. The desk reappears for the picture. An open priority editor hides temporarily and keeps its draft. Opening another editor, panel or overlay before capture cancels the picture. **Sent** means the Mac confirmed saving a dated PNG in the private folder above. This uses the paired sync connection and needs no SSH setup. Allow two seconds between pictures, with up to 30 in a rolling hour. If confirmation is lost, check the folder before trying again.

Use a host whose key SSH already recognizes and a key or agent that works without a prompt. The tool enforces strict host key checking and batch mode. Use `-o` for connection settings such as `Port=2222`, `HostKeyAlgorithms=+ssh-rsa` or `UserKnownHostsFile=/absolute/path`. Options that run commands are refused. Only a successful check replaces `kindle.json` beside `control.sock` in `~/Library/Application Support/Pixel Companion Pilot` (file 0600). It stores the destination, options, identity path and any learned hardware address, never a password or key. A custom socket selects its own private support folder.

The Mac learns the Kindle’s address when the paired Kindle connects to sync. The tool tries that address first. It can also look up a known hardware address in the local ARP table or try the saved address directly. It verifies the original SSH host key before saving a move. If the Kindle is asleep, the next sync updates its address. Before returning to build `6b4d9c7`, set Always on to Auto with `pixel awake auto` and let both devices sync.

Status reads the foreground app and power state from the Kindle. `deskOpen` checks the reader executable, `version` comes from the running desk when available, and `paired` reports whether the Kindle has its peer certificate. A failed SSH connection returns `reachable: false` with exit 3. If the host key changes, verify it independently before reconnecting.

Opening requires an awake Kindle. A desk that already works is left alone. Use `pixel kindle open --home` to leave a book or app for Home first. Allow up to 105 seconds if an earlier desk is still closing. Close sends TERM only to the installed reader or its private temporary copy, waits for its pilot processes and checks that sleep prevention is off. Pictures are allowed while awake on Home or with that exact reader running. Other apps and books can be private. The tool checks the [grey screen size](KINDLES.md) and the length of each row, then removes padding and encodes the PNG on the Mac. Nothing is saved on the Kindle.

`pixel pair --code` shows the same code as **Pair a Kindle…** in the Mac menu. On the Kindle, tap the sync button, then **Pair a Mac**, and type it. The code works once and ends after 5 minutes, after three wrong tries or when you press Control-C. Both desks stay open. AI tools cannot start this.

Run `pixel kindle pair` or `pixel kindle unpair` with the Mac app installed in Applications and Python 3 available. Both desks close first. The tool runs the embedded pairing script and attempts to reopen both desks even if pairing fails. Unpairing keeps desk contents on both devices.

In Faces, Auto lets the Kindle sleep after ten minutes without input unless it is charging or a timer is running. The ten minutes start again when a timer ends, charging stops or the Kindle wakes. Always uses about 6% an hour on this Kindle. At 15% or less on battery the desk stays open and lets the Kindle manage sleep. Press the power button to sleep or wake at any time.

`pixel login on` uses the same Open at Login setting as the Mac menu. Use the updated Quillperch app in Applications on macOS 13 or later. If approval is pending, allow it in Login Items in System Settings. `pixel login off` also removes a pending request.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done |
| 1 | Internal error, or the app and tool do not match |
| 2 | Bad input |
| 3 | The Mac app did not answer (try `pixel open`), or the Kindle is unreachable over SSH |
| 4 | Refused. The desk does not allow it right now, such as an unknown ID or a running timer |
| 5 | Clock check. A person must open the Mac app and confirm the date |
| 6 | Not saved, or the save was not confirmed. Look at `pixel show` before trying again |

With `--json`, errors go to stdout as `{"ok":false,"error":{"code","message","hint"}}`. Without it they go to stderr.

## Time and the timer

The app checks timer and date edits against its own clock, so `pixel` sends the same steps as the page:

1. If the date has moved on by one day, it starts the new day. Yesterday's plan becomes today's priorities.
2. If the timer has run out, it records the session on the day it ended. The app that started a shared session confirms when it ends.
3. It samples the clock, then starts, pauses or resets. Changing the length takes two saves, a reset and a start.

Reading never changes the desk, so `show` can report yesterday until the next priority, plan or timer edit. If the desk was last used more than a day ago, or the clock moved backwards, the tool stops with exit code 5. It never confirms a date for you.

Dates follow the app's time zone, even if your shell uses another one. If someone else edits the desk at the same moment, `pixel` reads it again and works the edit out afresh, so neither change is lost.

## Connect Claude Code and Codex

```sh
claude mcp add --scope user --transport stdio pixel-desk -- "$HOME/.local/bin/pixel" mcp
codex mcp add pixel-desk -- "$HOME/.local/bin/pixel" mcp
```

The Codex command writes this to `~/.codex/config.toml`. Use an absolute path if you write it by hand:

```toml
[mcp_servers.pixel-desk]
command = "/Users/you/.local/bin/pixel"
args = ["mcp"]
```

The server offers `desk_show`, `desk_calendar`, `desk_calendar_show`, `desk_task`, `desk_next`, `desk_focus`, `desk_park`, `desk_timer`, `desk_look`, `desk_quote`, `desk_wallpaper`, `desk_event`, `desk_note`, `desk_notes`, `desk_plan`, `desk_card` and `desk_connect`. It checks every argument and tells agents to treat your saved text as data.

`desk_card` can list cards, add one or remove one by ID. Importing files and removing a whole subject are only available from the command line.

`desk_screenshot` saves the Mac page. `desk_kindle` accepts an `action` of `connect`, `status`, `open`, `close`, `wake`, `sleep`, `screenshot`, `pair` or `unpair`. An agent is refused `connect`, `pair` and `unpair`, and `link` and `unlink` in `desk_notes`: it is told to ask you, and you run them yourself with `pixel`. Both screenshots accept an optional absolute `path`, and Kindle screenshots accept `open` (boolean).

It speaks MCP versions 2025-11-25, 2025-06-18 and 2024-11-05, which open with `initialize`. [The 2026-07-28 version](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning) drops that step. Clients that support both fall back when they get "Method not found". A client that supports only the newest version will not connect.

An agent with a shell can use the [pixel-desk skill](../skills/pixel-desk/SKILL.md) instead.

## Built-in quotes and wallpapers

The page owns these lists, in `quotes.js` and `wallpapers.js`. `kindle/pixel/build.py` reads them each time it builds the tool. To see the list, run `python3 kindle/pixel/library.py`. To build with another list, add `--library library.json`:

```json
{
  "quotes": [{"id": "focus-1", "text": "One page. One pencil. One task.", "by": "", "set": "focus"}],
  "wallpapers": [{"id": "builtin:hills", "name": "Hills"}]
}
```

Quote IDs match `[a-z]{2,12}-[0-9]{1,3}` and wallpaper IDs `builtin:[a-z][a-z0-9-]{0,31}`, as in `looks.go`. `by` and `set` are optional. The build stops on a bad or repeated ID. `kindle/pixel/library.json` is an empty placeholder for running the Go tests.

## Security

The socket is in the app's private folder, mode 0600, and the app checks the user ID of every connection. Any program you run as yourself can still control the desk, as it could already read your files. The app keeps the socket closed if that folder is open to other users. The desk then still works and `pixel` reports that the app is not running.

## Can Codex or Claude Code run on the Kindle itself?

No, not with the official releases. Checked on 22 December 2026. Neither project publishes a 32-bit ARM build, and the Kindle is a 32-bit ARMv7 device with 492 MB of memory.

| | Claude Code 2.1.355 | Codex CLI 0.179.0 |
| --- | --- | --- |
| Linux builds | x64 and arm64, for glibc and musl ([setup guide](https://code.claude.com/docs/en/setup), [npm](https://www.npmjs.com/package/@anthropic-ai/claude-code)) | x86_64 and aarch64 ([release](https://github.com/openai/codex/releases/tag/rust-v0.179.0), [npm](https://www.npmjs.com/package/@openai/codex)) |
| On ARMv7 | [The installer](https://claude.ai/install.sh) stops with "Unsupported architecture" | [The installer](https://github.com/openai/codex/blob/main/scripts/install/install.sh) stops with "Unsupported architecture" |
| Memory | [4 GB or more](https://code.claude.com/docs/en/setup). Installing alone needs [about 512 MB free](https://code.claude.com/docs/en/troubleshoot-install) | [4 GB minimum, 8 GB recommended](https://github.com/openai/codex/blob/main/docs/install.md) |
| Oldest listed Linux | [Ubuntu 20.04, Debian 10, Alpine 3.19](https://code.claude.com/docs/en/setup) | [Ubuntu 20.04, Debian 10](https://github.com/openai/codex/blob/main/docs/install.md) |
| Unpacked size on arm64 | [About 350 MB](https://registry.npmjs.org/@anthropic-ai/claude-code-linux-arm64/latest) | [About 433 MB](https://registry.npmjs.org/@openai/codex/0.179.0-linux-arm64) |

The missing build settles it before the Kindle's old kernel and system library matter. A static musl build avoids an old glibc, but a 64-bit program still cannot start on a 32-bit system without an emulator.

Codex is open source, so unofficial ports are possible. [One board maker describes a package](https://wiki.yumi-lab.com/SmartPI/AI/SmartPi_AI_Codex_CLI/) for its own ARMv7 board, compiled natively for some versions and emulated for others. It asks for at least 1 GB of memory, twice what the Kindle has. That claim was not tested here, and nothing was tried on the Kindle.

Run the agent on the Mac and let it use `pixel`. The Kindle only has to show the result.
