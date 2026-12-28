# Managed settings

An administrator can set rules for every user of a computer. Use
`/Library/Application Support/Quillperch/managed.json` on a Mac or
`/etc/quillperch/managed.json` on Linux. There is no path flag or environment
variable. These rules apply to the Go desk helper and `pixel` on that computer.
They do not set rules on another device or in the separate browser edition.

## Format

Use one UTF-8 JSON object of at most 64 KiB. All keys are optional. This
example allows Apple calendars and reminders, and leaves local desk edits on.

```json
{
  "version": 1,
  "connectors": ["calendars", "reminders"],
  "pairing": false,
  "markdown": false,
  "mcp": false,
  "screenshots": false
}
```

| Key | Type and default | Effect |
| --- | --- | --- |
| `version` | Integer, 1 | Only 1 is supported. |
| `connectors` | List of strings, all if absent | Allow only these connector IDs. An empty list allows none. |
| `pairing` | Boolean, true | Allow Kindle pairing and use of the paired sync link. |
| `markdown` | Boolean, true | Allow a linked Markdown folder. The notes connector must also be allowed. |
| `mcp` | Boolean, true | Allow the local tool server and its setup rows. |
| `screenshots` | Boolean, true | Allow pictures of the Mac and Kindle screens, including ones sent from the Kindle. |

Run `pixel connect list` with the app open to see IDs. Use the first column,
such as `calendars`, `ics`, `notes`, `kitestring`, `reminders`, `todoist`,
`notion` or `highlights`. IDs start with a lower case letter and use lower case ASCII letters,
digits or hyphens. An ID with no matching connector grants no access.
The list controls individual setup rows. The tool server cannot tell which
client started it. Set `mcp` to false to stop all use of `pixel mcp`.

Use JSON booleans, not strings or numbers. A wrong type, null, an unknown
key, a repeated key, a bad ID or any extra data after the object makes the
whole file invalid. Key names are case sensitive.

## Install and check

1. Save and check the file in a folder only the administrator can change.
   Use a regular file owned by root, mode 0644. Each folder from the root
   down must be owned by root, with no group or other write bit. Use mode
   0755 for the new folder. Do not use links, even for a parent folder.
   On macOS, extended access lists on the file or any parent also fail the
   check. Inspect permissions first. Do not change system folders to make
   the test pass.
2. As root, create the Quillperch folder at the path above. Install the file
   under a temporary name there, check its owner and mode, then rename it
   over `managed.json`. Replace it the same way for updates.
3. Run `pixel managed` as a desk user. It works with the app closed.
   `pixel managed --json` gives the status, reason if any and rules.
   A null connector list in this report means all. In the settings file
   leave the key out for that result.

A missing file leaves the usual choices in place. A file that is invalid,
unreadable or cannot be trusted turns off all five kinds of access. An
unsafe parent can hide the file. So once the Quillperch settings folder
exists, an unsafe parent also fails the check, even with no file in it.
Without that folder no rules are set, and nothing is turned off.

Windows has no managed settings yet. `pixel managed` reports `unsupported`
there. No file is read, no rule is enforced and nothing is turned off. Do
not count on these rules on a Windows computer.

The helper checks again on use and during background work. An operation
already in progress may finish. Reopen Connectors to see changes. To lift a
rule, replace the file or remove it as root. The desk keeps saved work,
including items copied from a connector, along with the link settings and
keys. A blocked link can resume on its next check. Pending changes can go
out then. A block does not erase copies on other devices or revoke access at
a provider.

These controls do not stop other software from reading files the user owns,
taking a screen capture or using the desk socket. Use system controls as well
if users can run their own builds or other clients.
