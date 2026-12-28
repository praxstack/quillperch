# Quillperch

A calm study desk for a jailbroken Kindle. It shows today's four priorities, a focus timer, revision cards and your next event on a paper-like screen that never sends a notification.

It works offline and needs no account. A Mac app is optional. It keeps the same desk on both, adds your calendars and lets you control everything from the command line.

![The desk on a Mac with a night sky, focus timer and priorities](docs/gallery/mac.png)

[See more screens](docs/gallery/README.md) · [Website](https://quillperch.vercel.app) · **Early version**

## What it does

| | |
| --- | --- |
| **Plan** | Four priorities a day, a note, and an evening plan for tomorrow |
| **Focus** | 25 or 50 minutes, breaks, or just 5 minutes to get going. The Now screen shows one task and one next step |
| **Hard days** | Park a stray thought without leaving the timer. There is no streak to break |
| **Remember** | Revision cards that come back in ten minutes, a day, then up to 90 days |
| **Look** | Seven looks, digital or analogue clock, quotes, wallpapers and your own pictures. Turn it any way up |
| **Connect** | With a Mac: calendars, Obsidian or any Markdown folder, Apple Reminders, Todoist, Notion, your Kindle highlights and an optional [focus timer](docs/ADD-ONS.md). All are off until you choose them |

## What you need

- A Kindle that is **already jailbroken** and has a launcher that opens scripts from the Documents folder. Quillperch does not jailbreak anything. The [Kindle Modding Wiki](https://kindlemodding.org/) explains how, and the risks.
- One of [five grey screen sizes](docs/KINDLES.md). Only the 2019 basic Kindle (10th generation, firmware 5.18.1.1.1) has been tried on the real device. All other models were simulated only.
- For the optional Mac app: an Apple silicon Mac with macOS 13 or later. Sharing Apple Calendar needs macOS 14.
- On Linux or Windows, a small helper can sync the desk and show it in your browser. It is new, and you [build it yourself](docs/LINUX.md).

For a school or company, see [Install without internet](docs/OFFLINE-INSTALL.md) and [Managed settings](docs/MANAGED.md).

## Install on the Kindle

You need a USB cable and any computer.

1. Download the Kindle zip and `SHA256SUMS` from this project's Releases page and nowhere else. Check it as in step 2 of [the Mac steps](#install-on-a-mac), or compare the checksum with any tool you have.
2. Unzip it and connect the Kindle.
3. Copy the files into place. Never replace the Kindle's own `documents` or `pixel-offline` folder: they hold your books and saved work.
   - Open **Copy into documents** inside `Pixel-Reader` and drag `OfflineDesk.sh` into the Kindle's own `documents` folder.
   - Open **Copy into pixel-offline** inside `Pixel-Reader` and drag everything in it into the Kindle's `pixel-offline` folder. Make that folder first if the Kindle has none. Replace matching files when asked. Replacing the small `app` folder inside it is safe: it holds no saved work.
   - Drag `START-HERE.txt` and `SHA256SUMS` to the top of the Kindle drive, next to `documents`.
4. Eject the Kindle and tap **Quillperch** in your library.
5. Tap **Start a new desk**.

The same steps update it later. First tap **Exit desk**, then copy your desk folder to a computer. If you don't like an update, tap the sync button on the desk, which says something like **Mac connected** or **Mac sync: off**. Tap **Go back**, then **Exit desk**, and open it again. **Go back** appears only when an earlier version is saved. If the desk does not open at all, copy the files again. [More about the Kindle version](kindle/reader/README.md)

## Install on a Mac

The Kindle works without this.

**Your Mac will warn you.** This is a free project without a paid Apple developer account, so Apple has not checked the app. Apple advises caution with such apps, and that is good advice. Continue only if you trust this project and the checksum matches.

1. Download the disk image and `SHA256SUMS` from this project's Releases page and nowhere else.
2. In Terminal, go to the download folder and run `shasum -a 256 -c SHA256SUMS --ignore-missing`. It must say `OK`. If it does not, delete the file.
3. Drag **Quillperch** to **Applications** and open it. When the warning appears, choose **Done**.
4. Open **System Settings > Privacy & Security** and scroll down to **Security**.
5. Choose **Open Anyway**. The button stays for about an hour after you tried to open the app.
6. If macOS asks whether Quillperch may accept incoming connections, choose **Allow**. The Kindle cannot sync without it.

Do this once for each new version. Do not turn off Gatekeeper for the whole Mac. If macOS says the app is damaged, delete it, download it again and check the checksum again. Apple has [its own instructions](https://support.apple.com/guide/mac-help/open-a-mac-app-from-an-unknown-developer-mh40616/mac).

You can also [build the app yourself](mac/README.md#build-and-check). [More about the Mac app](mac/README.md)

## Share one desk between them

This part is for people who are comfortable with SSH. You need:

- both devices on the same home network, with SSH over Wi-Fi turned on for the Kindle
- a key login. Run `ssh root@KINDLE-ADDRESS` once, check the host key it shows and make sure it lets you in without a password. The commands below refuse passwords and unknown keys.
- `python3` on the Mac. `xcode-select --install` adds it.

Open Quillperch on the Mac once. On the Kindle, tap **Exit desk** and go to the Home screen. Then, in Terminal, put your Kindle's address in place of `KINDLE-ADDRESS`:

```sh
pixel() { /Applications/Quillperch.app/Contents/MacOS/pixel "$@"; }
pixel kindle connect root@KINDLE-ADDRESS
pixel setup --dry-run
```

The last line only shows what would happen. If that looks right, this backs up the Kindle, installs Quillperch and pairs the two:

```sh
pixel setup
```

The `pixel()` line lasts until you close the Terminal window. Run it again in each new one.

If the Kindle already runs Quillperch, you can pair without SSH. Choose **Pair a Kindle…** in the Mac menu, tap the sync button on the Kindle, then **Pair a Mac**, and type the code.

After that an edit on one appears on the other. If the router gives them new addresses, the Kindle looks for the Mac by itself: it asks each address on your home network for the Mac's name, usually no more than every two minutes. The two devices recognise each other by keys made during pairing.

## Use the command line

Almost everything on the desk has a command. `pixel help` lists them all.

```sh
pixel task set 1 "Read chapter 4"
pixel timer start 25
pixel theme shelf
pixel kindle screenshot desk.png
```

`pixel mcp` lets AI tools such as Claude Code and Codex read and edit the desk. [Command guide](docs/CLI.md)

## Your data

- Your desk is a folder on your own Kindle and Mac. There is no server, account, tracking or advertising.
- The Kindle talks only to your paired Mac. Connectors run on the Mac and contact only the services you connect.
- Keys for Todoist and Notion, and private calendar links, stay in the Mac's Keychain.
- A desk backup contains your writing. Never attach one to a bug report.

[Security and privacy](SECURITY.md)

## Remove it

**First copy your writing to a computer.** It is in `pixel-data` on the Kindle drive. Older installs keep it in `pixel-offline/desk`.

**From the Kindle, over USB.** Once that copy is safe, delete `documents/OfflineDesk.sh`, `START-HERE.txt`, `SHA256SUMS` and the `pixel-offline` and `pixel-versions` folders.

**From the Kindle, with a Mac.** Run `pixel kindle unpair`. It opens the desk again, so tap **Exit desk** and go to the Home screen. Then run `pixel uninstall`. This keeps your desk on the Kindle. Add `--delete-desk` to delete it as well.

**Before you give the Kindle away,** also delete everything on its drive whose name starts with `pixel-` or `Pixel-report`. That includes `pixel-offline`, `pixel-data` and `pixel-backups`. `pixel-backups` holds copies of your desk from every setup, and no command removes your writing from it. If you ever paired with a Mac, the pairing key and older copies of your desk can also be in `/var/local/pixel-companion`, which you can only reach over SSH.

**From a Mac.** Under **Connectors**, disconnect Todoist, Notion and any calendar links first, so their keys and private links leave the Keychain. Quit Quillperch and move it to the Trash. Your desk stays in `~/Library/Application Support/Pixel Companion Pilot`, named after the app's old name. Delete that folder only if you no longer want your desk.

## When something is wrong

| Problem | Try |
| --- | --- |
| The desk does not open | Go to the Kindle's Home screen first, then tap the tile again. A reason appears on the screen |
| The Kindle does not sync | Check that both are on the same network and that macOS allows incoming connections for Quillperch. Then run `pixel status` |
| No calendar events | Run `pixel calendar status`, then `pixel calendar list` to see which calendars are shared |
| You want to report a bug | Tap the sync button on the desk, then **Save report**. Find `Pixel-report` at the top of the Kindle drive. It has device details and none of your writing |

## Build and contribute

Start with [Contributing](CONTRIBUTING.md). [How devices connect](docs/SYNC.md) describes pairing and sync, and the [build guide](distribution/CANDIDATE.md) covers release packages. The [first, browser version](docs/BROWSER.md) has its own page.

The code is licensed under [Apache 2.0](LICENSE). The screen helper uses XGB under [its own terms](third_party/XGB-LICENSE). Time zone names come from [Unicode CLDR](third_party/CLDR-LICENSE). The browser version can show weather from [Open-Meteo](https://open-meteo.com/), whose data is under CC BY 4.0.

Quillperch is an independent project. It is not made, endorsed or supported by Amazon or Apple. Kindle is a trademark of Amazon.com, Inc. or its affiliates.
