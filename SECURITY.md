# Security and privacy

This is an early version. Only the latest release gets security fixes. Limit the browser version to loopback or an isolated trusted network. HTTP offers no transport confidentiality. Keep pairing codes, browser storage, exported journals and source snapshots private. An address or a discovery result cannot establish identity.

On the Kindle the pairing key lives in `/var/local/pixel-companion`, private to root. Each time the Kindle starts, its own software gives that whole area to the group its reading software runs in. The desk takes its folder back the next time it opens. Between a restart and that moment, the Kindle's own software could read the key or change the files. The desk cannot prevent this without changing how the Kindle starts, which it never does.

Report a weakness privately with **Security → Report a vulnerability** on GitHub. Only the maintainer sees it. Do not put sensitive details in a public issue.

Include affected version, platform, impact and a minimal synthetic reproduction. Do not include addresses, device identifiers, calendars, secrets or personal screenshots. The maintainer confirms the problem privately, fixes it with a test, and publishes the details after the fixed release is out.
