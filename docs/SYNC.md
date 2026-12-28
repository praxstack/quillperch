# How devices connect

The Mac app works offline on first launch. The [Connections menu](../mac/README.md#back-up-to-a-second-mac) supports public card exchange and three independent session permissions for receiving backups, sharing busy times and sharing desktop timer observations. The app ships without a configured peer and opens no LAN listener at startup. The feeds and backups on this page stay between two Macs. A Kindle shares its whole desk in a different way, described in [the Mac guide](../mac/README.md#share-one-desk-with-a-kindle).

The native app reads enabled sources on demand through a supervised pipe. Each request is limited to one source and receives a fresh ID. Unknown IDs and late responses are discarded. Source reads stop when the session ends. Calendar consent requires an explicit native action. The helper checks response fields, scope and expiry before forwarding an observation. It does not run the developer Python adapter in this mode.

## Switching adapters

On a paired Mac, use [Change Sender Network](../mac/README.md#change-wi-fi-or-ethernet) to switch the Bonjour interface. Manual and Automatic hold a shared lock on the sender identity directory. Pause cancels discovery and outstanding requests, invalidates earlier responses and releases the lock before acknowledging the change. An edit takes an exclusive lock, checks the old value and the active private scope, writes a private sibling, syncs it, renames it, syncs the directory and reads the selection back. A stale selection, a direct endpoint or a symlink fails the check. No network permission is granted by editing. The separate hosted reader still uses its original browser origin.

## Sharing permissions

From 0.21 the sender requests current session permissions with `X-Desk-Sharing: 1` on the paired clock request. The receiver adds three booleans under `sharing` for `backups`, `timer` and `calendar`. A missing sharing object allows legacy feed reads only. Invalid permission data fails the check. The sender waits for explicit backup acceptance before sending any records and skips disabled feeds. Pausing clears the last report. The receiver still checks each operation independently, including when sharing stops after a successful check. Older senders may attempt uploads without a preflight, so update both Macs.

## Pair a Kindle with a short code

This is separate from the Mac-to-Mac connection above. The code is made of two parts. The first is the Mac's place on its network, three digits on the usual /24 and more on larger networks. The last six digits are the secret, from the system's random source. A Mac on two networks shows one code for each.

The Mac listens on TCP port 9445, on its private addresses, only while a code is on the screen. The Kindle only dials, and only the address in the code. Each message is a two-byte length and at most 4,096 bytes of JSON:

1. Kindle to Mac: `{v, card, share}`, its public certificate and its SPAKE2 share.
2. Mac to Kindle: `{v, card, share}`, the same for the Mac.
3. Kindle to Mac: `{v, confirm}`. The Mac counts a wrong one. A right one uses up the code, closes the listener, stores the pairing on the Mac and starts sync there.
4. Mac to Kindle: `{v, confirm, box}`, or `{v, error, left}`. The box holds the Mac's sync addresses, encrypted with a key from the exchange. The Kindle checks the confirmation before it stores anything.

Until the pairing is final a `.new-pairing` file marks it on each side. Either side removes a marked pairing when time runs out, when pairing is stopped or at the next start.

1. The Kindle asks `HEAD /v2/sync/pairing` over the new mutual TLS connection. The Mac answers 204 and changes nothing, because the answer can be lost.
2. When the answer arrives, the Kindle removes its mark. Without an answer in 25 seconds it forgets the pairing.
3. The Kindle asks `HEAD /v2/sync/paired`, again and again for up to 20 seconds. The first one to arrive makes the pairing final on the Mac, which answers 204. Any request of sync does the same. Without one in 60 seconds the Mac forgets the pairing.
4. With the answer the Kindle says it is paired. Without it the Kindle says that the Mac did not confirm. It keeps its half, because the Mac may have it too. Either way sync starts.

Both requests need the paired certificate and have no body. A cut at each point leaves this:

| Cut | Kindle | Mac |
| --- | --- | --- |
| Before the first request arrives, or its answer is lost | Not paired | Not paired |
| Power cut after that answer, before the Kindle removes its mark | Not paired | Not paired |
| After the mark is removed, before the second request arrives | Paired | Not paired |
| The answer to the second request is lost | Paired | Paired |

The third row is the only one that leaves one side paired. About a minute without the Mac, the connection or the Kindle is enough. If they meet again within that minute, sync finishes the pairing. Otherwise unpair the Kindle and start again. The Mac says so too. The Mac is never left paired alone.

The exchange is SPAKE2 from RFC 9382 with P-256, SHA-256, HKDF and HMAC. The Kindle is A and the Mac is B. Both certificate fingerprints are part of the additional data, so a swapped certificate changes the confirmation keys. Tests check the four P-256 vectors in the RFC. One difference from its advice: the secret is hashed with SHA-512, not a slow password hash. Nothing derived from it is stored and an eavesdropper has nothing to test guesses against.

A code ends after one use, 5 minutes or 3 wrong tries. It also ends 15 seconds after the window or command stops asking for its status. Someone on the same network can use up the three tries and force a new code. Each try has a one in a million chance.

The Mac app uses `POST /pair` on the private control socket with `{action, id, replace}`, where the action is `start`, `status`, `stop` or `unpair`. A `start` with `replace` unpairs the Mac, but only after it has a port to listen on. The Kindle page uses `POST /v2/pair` with an empty body, `code DIGITS`, `stop` or `unpair`. Neither the code nor a key is put in a log, an argument or a file on the USB drive.

## Kindle highlights

The Kindle asks `GET /v2/sync/highlights` over the same mutual TLS connection, once a minute while the desk is on its screen and connected. The Mac answers 404 while the connector is off, and an older Mac always does. The Kindle then asks again after five minutes. Otherwise the body is the tag of the Mac's copy, empty before the first one. The tag is the size and time of `My Clippings.txt`, or `none` when the Kindle has no such file.

If the tag differs, the Kindle sends the file with `POST /v2/sync/highlights` and the new tag in `X-Pixel-Highlights`. The Mac answers 204. The body holds whole entries from the newest 4 MiB. The Mac keeps it as `highlights/clippings.txt` in the private desk folder until the connector is disconnected. Highlights are not part of the desk itself, so sync and desk exports leave them out.

## Try it with disposable data

Run these commands at the repository root with Go, Python, uv and Playwright Chromium available. The [browser exercise](../test_link.py) sets up temporary identities, synthetic feeds and a local receiver. It makes no changes to your personal calendar or timer.

```sh
(cd kindle && go test -race ./offline)
uv run --with playwright==1.66.0 python test_link.py
```

## Manual development setup

Build the desktop helper with [build.py](../kindle/offline/build.py). In the examples, set HELPER to that executable and MAC and READER to two different, absent absolute directory paths under a private folder. Avoid symlinks. The reader role here runs on a desktop.

```sh
"$HELPER" -link create -role mac -home "$MAC"
"$HELPER" -link create -role reader -home "$READER"
```

Each command prints a fingerprint. Exchange only the two public.pem files. Verify each fingerprint directly on the originating device through a separate trusted channel. Set MAC_FP and READER_FP to those confirmed values. Keep the private keys on their respective machines. Directory permissions must be 0700 and private files 0600.

```sh
"$HELPER" -link enroll -role mac -home "$MAC" -public "$READER/public.pem" -fingerprint "$READER_FP"
"$HELPER" -link enroll -role reader -home "$READER" -public "$MAC/public.pem" -fingerprint "$MAC_FP"
"$HELPER" -link serve -home "$MAC" -address 127.0.0.1:9443
```

Leave the receiver running. In a second terminal with the same variables, run the clock check.

```sh
"$HELPER" -link check -home "$READER" -address 127.0.0.1:9443
```

The receiver starts with clock access only. To allow a source, restart it with an absolute path to the reviewed [adapter](../peer_feeds.py) using `-adapter` and select `-calendar`, `-timer` or both. This runs local code as the service user and can read personal data. The adapter reports busy intervals and timer observations. It cannot create events or start a timer.

To accept backups, supply `-accept-backups` with a separate existing private directory. For one explicit upload, use the following command with a closed test desk that has at least one saved change in this version.

```sh
"$HELPER" -link backup -home "$READER" -address 127.0.0.1:9443 -store "$DESK"
```

## Consent and recovery

For the desktop UI, pass `-peer-home` and `-mac-address-file` at launch or use the [Mac pilot folder layout](../mac/README.md). Store one private IPv4 address and port in the private candidate file. Each new pass rereads it. A changed address still requires the enrolled certificate. The two processes authenticate each other with TLS and refuse redirects. The macOS build also accepts the Bonjour setting below.

Open **Saved here** and choose **Manual** then **Sync now**, or choose **Automatic** while the desk is visible. Backup requires another confirmation. The Mac stores separate plain JSON files containing private desk data, including drafts and reflections. Keep them private. The receiver rejects conflicting bytes for an existing revision. Acknowledgements identify the desk lineage, revision and checksum. Restore into a separate desk and verify it before relying on the copy.

Pause stops further attempts. A received file may already exist. After restarting, the user must select a mode and allow backups again. The latest saved revision doubles as the pending snapshot. Newer saves replace unsent ones. Once you allow backups, the desk compares that snapshot with a private receipt for this Mac and lineage. The receipt records the last confirmed revision and checksum. It contains no notes, grants or feeds. A missing, stale or damaged receipt leaves the newest saved edit pending. The next authorized pass can retry the same upload without making a duplicate.

A receipt confirms past delivery. It does not check whether someone later removed a file from the Mac. Keep an independent backup. A fresh restore has its own lineage after its first edit. It cannot inherit confirmation or consent.

To retire an identity, stop the processes and run `"$HELPER" -link revoke -home "$MAC"` on the Mac or use the reader home on the other side. Keep the revocation marker. Create fresh identities for a new enrollment. Revoking access leaves existing copies in place.


## Find an enrolled Mac after its address changes

This opt-in experiment requires two macOS processes built with cgo. The ordinary pilot starts paused. The ARM build has no discovery implementation. Using the Mac app alone does not change the original hosted desk.

On the receiver, select the local Wi-Fi or Ethernet interface for a trusted network. Set INTERFACE to its system name. Use the following command in place of the fixed address example.

```sh
"$HELPER" -link serve -home "$MAC" -bonjour "$INTERFACE"
```

The service checks the selected interface every three seconds. It waits for a private IPv4 address, binds that address on TCP port 9443 and advertises through Bonjour. It closes the listener and withdraws the old service when the address changes. The command must remain running. It creates no login item. Stop it before joining an untrusted network. An interface name can stay the same across different Wi-Fi networks.

On the client, put `bonjour:en0` in the private candidate file, replacing `en0` with the client's selected interface. Select **Automatic** to browse while the desk is visible. **Manual** starts a five-second search only on **Sync now** and tries a single candidate. **Paused** cancels the search and any outstanding requests. A backgrounded window stops renewing its search after at most 13 seconds without a visible poll. In-flight work may finish. The desk stays usable if multicast is unavailable or the OS denies local network access.

The local advertisement exposes a random service name, service type, private IPv4 address, port and the system's Bonjour hostname to the local network. Keep enrollment material private. The client accepts only private IPv4 addresses on the selected subnet and the fixed service port. It keeps up to 16 candidate names. It verifies the enrolled certificate before exchanging desk data. A failed certificate check excludes that address for this process. A new address can still succeed. A fresh announcement can bypass an earlier connection delay. No discovery result replaces an enrollment.

The automated test uses Apple's local-only Bonjour scope. It never advertises the fixture on Wi-Fi. Separate loopback tests use disposable identities. Actual lease changes across two machines, login, reader networking and the two-minute recovery target still need physical evidence.

### Calendar coverage and retries

A blank calendar is meaningful only while the source is current. Calendar times stop at the end of the reported window. A saved snapshot expires at its cutoff, even if the last meeting runs longer. Live Mac Calendar coverage ends at midnight after tomorrow in the Mac’s time zone. Older live sources may omit that boundary. Version 0.17 requests it explicitly, while older clients keep their original response format.

In Automatic mode, a failed feed retries after 5, 15, 30 and then 60 seconds, with up to five seconds of jitter and the next visible poll. Calendar retries leave the timer on its own schedule. Denied feeds keep the normal polling interval. Manual mode waits for **Sync now**.
