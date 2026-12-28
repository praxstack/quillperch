# Security and privacy

Only the latest release gets security fixes. Use a trusted computer, reader
and local network. A desk can hold private writing, school work and calendar
details. Keep the screen, backup files and pairing codes private.

## What is saved

- **Mac.** In the user Library, look under
  `Application Support/Pixel Companion Pilot`. The original desk is in
  `desk`. Restored desks have their own folders. The app also keeps calendar
  choices in user defaults. The `Sync` folder holds the Mac's private key,
  its public certificate and the paired certificate. The Mac can save the
  last reader address in `reader-ip`. The optional SSH setup saves a target,
  options, key path and any learned hardware address in `kindle.json` beside
  the control socket. The key path points to a separate file.
- **Kindle.** The desk is in `pixel-data/desk` on the USB drive or, for an
  older install, `pixel-offline/desk`. Setup over SSH can leave copies in
  `pixel-backups`. A report you request can also be on that drive. The key
  and certificates are separate, in `/var/local/pixel-companion` on internal
  storage. That folder can also hold a copy made before the desks first met.
- **Linux or Windows helper.** The desk, pairing key and tokens are in the
  folder named in the [Linux and Windows guide](docs/LINUX.md). Tokens and
  private calendar links there are plain files, not in a system keychain.
  On Windows the helper closes that folder to other accounts, except
  administrators, when it starts. [Managed settings](docs/MANAGED.md)
  are not enforced on Windows.
- **Both desks.** The helper writes two generations, `state.A` and `state.B`.
  These can include priorities, notes, cards, timer history, settings and
  an optional rounded location. The desk folder can also hold pending drafts,
  other versions of edits, a calendar copy, sync records and PNG files in
  `assets`. Editing or clearing an item need not erase all earlier copies.
- **Connectors.** The Mac stores connector settings, task links and cached
  calendar data in the desk folder. Private calendar links and access tokens
  for Todoist and Notion use the Mac Keychain. A linked Markdown folder has
  its own copies of text. Its sync service, if any, can copy those files.
- **Exports and pictures.** Backups go where you save them. A portable desk
  backup can contain text, drafts and pictures. Screen captures go to
  `Pictures/Quillperch` by default or to the file you choose with `pixel`.
  A picture sent from the Kindle is saved on the Mac.

Quillperch does not encrypt desk files, exported backups, screen captures or
the pairing key files at rest. Checksums help spot damage. They cannot prove
who wrote a file if someone can replace the checksum too. Protect backups
separately. Removing an app or ending a pairing does not wipe saved work.

## Connections

The installed desk works without a cloud account. These are the usual
connections. Do not forward local ports to the internet.

| From and to | Transport | What crosses the link |
| --- | --- | --- |
| Desk page to its own helper on each device | Loopback HTTP, TCP 8788 | The local page, desk view, edits, drafts and controls |
| Mac app and `pixel` to the Mac helper | Unix socket `control.sock` in the support folder | Commands, state, calendar data and Mac picture requests |
| Browser and `pixel` to the Linux helper | The same loopback HTTP and a Unix socket in the data folder | The same as on the Mac |
| `pixel` to the Windows helper | Loopback HTTP on a port that changes. The address and a secret are in a file in the user's own folder | Commands and desk state |
| Kindle to Mac during code pairing | TCP 9445 on local IPv4 interfaces | Pairing messages and public certificates |
| Paired Kindle to Mac | TLS on TCP 9444 | Desk changes, calendar copies, pictures, sync state and connector status |
| Kindle looking for the Mac | UDP 5353 | Local name queries by multicast and, if needed, to individual addresses on the local network |
| Optional Mac to Mac sharing | Bonjour discovery and TLS on TCP 9443 | Selected backups, calendar busy times or a timer |
| Optional Mac setup and Kindle control | SSH, TCP 22 by default or the configured port | Install files, pairing, commands and requested reader pictures |
| Mac to a calendar link, Todoist or Notion | HTTPS, TCP 443 by default | The link or service token, requests, returned items and applicable task updates |

The link reader checks public addresses on each dial, including redirects.
A link can specify its own port. Apple calendars and reminders use the Mac's
system services. Those accounts can sync with their providers. The Mac can
send task completions back to the selected service. Items copied to the
desk can reach the paired reader.

`pixel mcp` uses standard input and output. Its client can read or change
desk content and may send results to other services. Treat saved text,
calendar titles and tool output as untrusted input. Check the client's
permissions before enabling it. See [managed settings](docs/MANAGED.md)
for ways to limit access.

## How access is checked

The helper gives its launcher a one-use grant in the URL fragment. The page
exchanges it for an HttpOnly, SameSite session cookie and a write token.
The helper checks the host and checks the origin on page posts. Loopback
HTTP is still plain text. The Mac control socket has mode 0600. The helper
checks the connecting user with the operating system. Other programs running
as that user can still control the desk and read its files.

For code pairing, part of the code locates the Mac. The last six digits are
a random secret. The Mac limits a code to five minutes and three wrong
confirmations. The two sides use SPAKE2 and bind their key confirmations to
both certificate fingerprints. The code itself is not sent over the wire.
The address list sent after confirmation is encrypted with AES-GCM. Anyone
who sees the code while it is live may try to pair. Close the pairing window
if you did not start the request.

For pairing through `pixel` over SSH, verify the Kindle's SSH host key first.
The tool requires strict host key checks and batch mode. The pairing script
exchanges public certificates and checks the fingerprints on both sides.
A trusted address or a discovery reply alone cannot identify a device.

Each desk makes its own Ed25519 key. Sync requires TLS 1.3, client and server
certificates and a match to the exact peer certificate saved at pairing.
The certificates are issued for about a year. Keep both clocks set correctly.
Network observers can still see addresses, discovery queries and the timing
and size of traffic. Unpair on both devices if one is lost or a key is exposed.
Review SSH access and service tokens separately.

## Limits on the reader

A jailbroken reader runs local programs with broad rights. Anyone who can
read its USB drive can copy the desk. Someone who can change programs there
can replace both code and checksums. The desk tries to keep its internal key
folder private to root. On restart the Kindle's own software gives its reading
group access to that area. The desk takes back the folder when it next opens.
In that gap the reader software could read the key or change files. The desk
does not change how the Kindle starts.

## Older browser edition

The separate [browser edition](docs/BROWSER.md) stores the desk in browser
local storage for that origin. The Python server uses TCP 8787 by default.
It can listen on a network interface. Its eight-digit pairing code and
reader cookie travel over plain HTTP. A network observer could copy or change
traffic. Use loopback or an isolated trusted network. The Mac keeps config
and pairing records in `Application Support/KindleDesk` in the user Library.
Optional weather lookups send coordinates to Open-Meteo over HTTPS.
The optional timer reader can query a local service on TCP 4747.

## Report a problem

Use **Security → Report a vulnerability** on the project's GitHub page.
Report privately. Include the affected version, platform, impact and the
smallest steps that show the problem with made-up data. Leave out private
addresses, device IDs, keys, codes, tokens, real calendars, desk files and
personal screenshots. Keep sensitive details out of public issues.
