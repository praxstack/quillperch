# Quillperch · Release packages

Nothing here installs by itself. The Mac app has no paid Apple signature, so macOS warns before the first launch.

| File | How to use it |
| --- | --- |
| **browser.zip** | Extract into a new folder. In Quillperch run `python3 desk.py` and open [the local desk](http://127.0.0.1:8787/). Stop with Control-C. Work stays in that browser profile at the same address. |
| **Mac-pilot…dmg** | For a Mac with the matching architecture. Back up any existing desk and quit first. Open the image in Finder and read README.txt. For an update, quit the installed app and open the copy inside the image to check your backup before replacing anything. If macOS blocks it, check the checksum first, then use Open Anyway in System Settings, or build it from source. Never turn off Gatekeeper. |
| **Kindle.zip** | The Kindle program, copied by USB. The target is an already configured 10th-generation Kindle Basic with firmware 5.18.1.1.1. Other models are untested. Copy your desk folder to a computer before installing it over an older version. Read kindle/reader/README.md and kindle/probe/README.md in the source archive. |
| **source.zip** | All three build inputs, contributor tests, licenses and a synthetic screenshot gallery. Start with README.md. No Git history or personal settings are included. |

The Mac pilot targets macOS 13 on the recorded architecture. Calendar sharing requires macOS 14. The Kindle program is used daily on one Kindle Basic. Older macOS versions, a pair of Macs and other Kindle models are untested. The app is in English. This independent project has no manufacturer endorsement.

## Verify before opening

Run `shasum -a 256 -c SHA256SUMS` in the review folder. Each ZIP also has a manifest inside its top folder. Checksums detect changed bytes. Verify the source and signer independently. The disk image has no Developer ID or notarization. Keep the old application, its matching backup and the original browser profile. Restore into a new folder before comparing records. Never open a newer desk with an older helper.

## Rebuild the review set

In a clean, reviewed Git checkout on a Mac, install Python 3.11+, Go 1.23+, Xcode Command Line Tools and Gitleaks. Preload the pinned module with `(cd kindle && go mod download && go mod verify)`. Then choose a new output path.

```sh
python3 distribution/test_candidate.py
python3 distribution/candidate.py /tmp/pixel-review
(cd /tmp/pixel-review/review && shasum -a 256 -c SHA256SUMS)
```

The builder exports only committed paths named in distribution/source.txt. It scans that tree and compiles the native packages from the export with Go dependency downloads disabled. Missing source, symlinks, unreviewed Go modules, invalid checksums and failed native smoke tests stop the build. The completed review folder appears only after all packages pass. The source and browser ZIPs use fixed timestamps. Toolchain changes can affect the reader executables. Disk image metadata and local signing can vary between builds.

For a source ZIP without Git, use the individual builders in mac/build.py and kindle/reader/build.py. The browser version runs directly from the source root. The combined review command requires a commit to record provenance.

**build.json** records the source revision, source archive digest and tool versions. **components.json** inventories the application, Go runtimes, linked Go modules and native binary digests. System frameworks and fonts come from the OS. Before publishing, read the privacy and licence notes again and let someone else review the commit.
