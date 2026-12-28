# Install without internet

The Kindle can run the desk on its own. The Mac app can too. Pairing is
optional and uses a local network. Neither install below needs SSH or a
download on the target computer.

## Prepare the files on a connected computer

1. Get one release from the project's Releases page. Take `SHA256SUMS`
   and the Kindle ZIP, the Mac disk image, or both. Keep the file names.
   The release builder uses names like `Quillperch-VERSION-Kindle.zip`
   and `Quillperch-VERSION-Mac-pilot-arm64.dmg`.
2. Keep a trusted copy of the release checksums separate from the files
   you carry. If someone can replace both files and sums, a match does
   not show who made them.
3. Copy the files to a clean drive. On the offline computer, copy them
   into a new folder. Check each archive before opening it. Use the
   release manifest, not the second file of the same name inside the ZIP.

## Check the download

In that folder, use one of these commands. Replace `FILE` with the exact
name of the ZIP or disk image. Repeat for the other file if you have both.

| System | Command |
| --- | --- |
| Mac | `shasum -a 256 "FILE"` |
| Linux | `sha256sum "FILE"` |
| Windows PowerShell | `Get-FileHash -Algorithm SHA256 -LiteralPath "FILE"` |

Find the line for that exact name in the trusted `SHA256SUMS`. Compare all
64 hex digits, ignoring upper or lower case. Stop if the name is missing
or the sums differ. Get another copy from the trusted source.

## Kindle by USB

Use a Kindle that is already jailbroken and can run scripts from Documents.
Check that its [grey screen](KINDLES.md) is on the list. Only the 2019 basic
Kindle has been tried on a real device. Use a cable that carries data.

1. For an update, tap **Exit desk** first. Connect by USB and copy the
   saved desk to a private backup on the computer. Look for
   `pixel-data/desk` or, on older installs, `pixel-offline/desk`. Keep
   both if both exist. Resolve which copy to use before you update.
2. Unzip on the computer. Open `Pixel-Reader`. Keep the Kindle's own
   `documents` and `pixel-offline` folders in place. Replacing either
   folder can lose books or work.
3. From **Copy into documents**, copy `OfflineDesk.sh` into the Kindle's
   `documents` folder. From **Copy into pixel-offline**, copy the contents
   into `pixel-offline` at the top of the Kindle drive. Create that folder
   if needed. Replace matching program files and the small `app` folder
   inside it. Leave saved desk folders alone.
4. Copy `START-HERE.txt` and the **inner** `SHA256SUMS` from `Pixel-Reader`
   to the top of the Kindle drive, alongside `documents`.
5. Eject the drive. Open **Quillperch** in the Kindle library. On a new
   install choose **Start a new desk**. For an update, check your saved
   work. If it is missing, stop and keep the backup.

## Mac app

Use the arm64 image on an Apple silicon Mac with macOS 13 or later. For an
update, use **File → Back Up Desk** in the old app, check the backup and
quit. Keep the old app and backup together until you have checked the new
copy.

1. If this is a managed Mac, have the administrator install the
   [system rules](MANAGED.md) before first launch.
2. Open the checked disk image. Drag **Quillperch** to **Applications**.
   Eject the image. Open the copy in **Applications**.
3. The local build is signed for local use. If macOS blocks it, check
   your site's rules. Only if you trust this copy and have approval, close
   the warning and use **System Settings → Privacy & Security → Open Anyway**
   for this app. Leave Gatekeeper on. If the Mac reports damage or your
   site blocks the app, stop and ask the administrator.
4. Open the desk. You can check the rules in Terminal without starting the
   app with `/Applications/Quillperch.app/Contents/MacOS/pixel managed`.
   Check saved work after an update. On a new desk, try a priority and
   reopen the app to check it was saved.

To share between devices, put both on the same trusted local network and
allow the Mac app to accept local connections. Choose **Pair a Kindle** on
the Mac. On the Kindle tap the sync button, then **Pair a Mac**, and type
the code shown on the Mac. Skip this step if pairing is off. Internet feeds
and remote task lists need access to their providers to refresh.
