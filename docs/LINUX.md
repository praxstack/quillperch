# Quillperch without a Mac

The Mac app is optional. On Linux and Windows a small helper keeps your desk, syncs it with a paired Kindle and shows it in your browser. The `pixel` command works as on a Mac. **This is new and early.** The table says what has been tried.

| System | State |
| --- | --- |
| Linux on a 64-bit Intel or AMD computer | Automatic tests run the real helper, its page and sync with a second desk that stands in for the Kindle. Not yet used with a real Kindle |
| Linux on a 64-bit ARM computer | Builds. Not run |
| Windows on a 64-bit Intel or AMD computer | Automatic tests run the real helper, a second desk and sync in a Windows emulator. Not yet used on a real Windows computer or with a real Kindle |

## Build it

There is no download for Linux or Windows yet. You need Python 3.11 or newer and Go 1.23 or newer. For Windows, see [Windows](#windows). On Linux, run in this project's folder:

```sh
mkdir -p ~/.local/lib/quillperch ~/.local/bin
python3 kindle/offline/build.py ~/.local/lib/quillperch/desk-server
python3 kindle/pixel/build.py ~/.local/lib/quillperch/pixel
ln -s ~/.local/lib/quillperch/pixel ~/.local/bin/pixel
```

Keep `desk-server` and `pixel` in the same folder. The builders refuse to replace a file, so to update, run `pixel login off`, stop the helper as shown below, delete the two files and build again.

## Use it

```sh
pixel open                # starts the helper and shows the desk in your browser
pixel login on            # starts the helper whenever you log in (systemd)
pixel pair --code         # shows a code to type on the Kindle
pixel status              # is the helper running, and is the Kindle in sync
```

`pixel open` gives the browser an address that works once, for five minutes. Opening the desk again locks the page before it. Closing the page leaves the helper running, so the Kindle keeps syncing.

To pair, install Quillperch on the Kindle first, as in the [README](../README.md#install-on-the-kindle). Both must be on the same private network. If your computer has a firewall, let the Kindle reach TCP port 9444 for sync, and 9445 while a code is on the screen.

**To stop the helper** when it was started by `pixel login on`, run `systemctl --user stop quillperch`. Otherwise find it with `pgrep -a desk-server` and end that one process. It finishes a running save first.

## Windows

In PowerShell, in this project's folder, run:

```powershell
$app = "$env:LOCALAPPDATA\Programs\Quillperch"
mkdir $app
python kindle\offline\build.py "$app\desk-server.exe"
python kindle\pixel\build.py "$app\pixel.exe"
& "$app\pixel.exe" open
```

You can also build both files on a Mac or on Linux: add `--target windows/amd64` to each build command.

- **Pair** with `pixel.exe pair --code`. When Windows asks, allow `desk-server.exe` on private networks only.
- **Start it when you sign in:** `pixel login` does not work on Windows. Press Windows+R, open `shell:startup` and put a shortcut to `pixel.exe` there, with `open` after the name under **Target**. It also shows the desk.
- **Stop it** in Task Manager: end `desk-server.exe`. Saved changes are safe.
- **Your desk** is in `%LocalAppData%\Quillperch`. Windows keeps other accounts out of that folder, and Quillperch relies on that: tokens and the pairing key are files there without further encryption. `QUILLPERCH_DATA` must therefore name a folder inside your own user folder.
- **A Markdown folder** cannot be linked on Windows yet.

## What needs a Mac

Calendars from the system, Apple Reminders, KiteString, pictures of the Mac window and HEIC pictures. The desk says so when you ask for them. Calendar links, Todoist, Notion, a Markdown folder (not on Windows) and the tools for Claude Code and Codex work here too. You find them under **Connectors** on the desk.

## Where things are

Everything is in `~/.local/share/quillperch`, or in `$XDG_DATA_HOME/quillperch`. Set `QUILLPERCH_DATA` to a full path to use another folder.

| | |
| --- | --- |
| `desk` | Your desk, its pictures and [old years](../kindle/offline/README.md#old-years) |
| `Sync` | The pairing key. Private to you |
| `keys` | Tokens and private calendar links. A Mac keeps these in its Keychain. Here they are files that only your account can read, without further encryption |
| `helper.log` | Why the helper could not start, if `pixel open` started it |

**Back up** the desk with the helper stopped:

```sh
~/.local/lib/quillperch/desk-server -transfer export -store ~/.local/share/quillperch/desk -file ~/desk-backup.json
```

To restore, run `desk-server -transfer preview -file ~/desk-backup.json`, check the counts, then rename the old `desk` folder and run `desk-server -transfer restore -store ~/.local/share/quillperch/desk -file ~/desk-backup.json -expected DIGEST` with the digest that the preview printed. If the helper says that it cannot open the desk safely, keep the folder and restore a backup in the same way.
