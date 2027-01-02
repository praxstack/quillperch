# Contributing

Start with a synthetic browser profile. Protect real work before testing. Do not use personal calendars, timers or credentials as fixtures. Keep reader installation optional. Include a focused regression test and describe affected screen sizes, both landscape directions, keyboard use, entry and exit behavior. Read the [design rules](docs/DESIGN.md) before you add a look or change a screen.

## Full source review on Apple Silicon

Use a trusted full source checkout or source ZIP. The smaller browser ZIP supports the browser checks below. For the full run, quit the offline Mac pilot to free loopback port 8788. Use Python 3.14, Xcode Command Line Tools, Go, Node, Lua and Gitleaks. The reference versions are Python 3.14.7, Go 1.27.5, Node 26.15.1, Lua 5.5.1 and Gitleaks 8.30.1. Install the pinned Python wheels in a fresh environment.

```sh
python3.14 -m venv .venv
source .venv/bin/activate
python -m pip install --only-binary=:all: --require-hashes -r distribution/review-macos.txt
python -m playwright install --only-shell chromium
go -C kindle mod download
python distribution/review.py
```

The last command copies the listed source files into a temporary directory. It uses a separate home folder for synthetic tests and leaves your running services alone. It checks Python, JavaScript, shell and Swift, runs Go race tests, exercises the browser and offline launcher, then builds temporary Mac and reader packages. It stops on failure. Keep other programs off port 8788 for the duration. Run only reviewed code. Temporary folders separate test data. They do not sandbox code.

In a clean Git checkout, add `--package /tmp/pixel-review` to the final command to keep a checksummed review set at a new location. A source ZIP has no Git history, so omit this option there. The optional GitHub workflow is manual and read-only. It builds on an Apple Silicon Mac runner and publishes nothing. Nothing is retained unless you tick **keep**: then the checksummed review set, with the Mac and Kindle packages, stays on the run's page for 14 days, where anyone signed in to GitHub can download it. That way a release can be built without owning a Mac. Check runner costs and review the chosen commit before dispatching.

These checks use synthetic data. Real reader testing, login tests in a disposable macOS account, independent approval and release signing remain separate. The optional Kitestring integration smoke needs a separate companion checkout and is outside this standalone suite.

## Browser preview checks

Run from the source root with Python 3.11+, uv, Chromium and Go 1.23+ installed.

```sh
python3 -m unittest test_agenda test_kitestring test_pairing test_server test_launcher test_home
uv run --with playwright==1.66.0 playwright install chromium
for test in test_display.py test_pixel.py test_faces.py test_recovery.py; do
  uv run --with playwright==1.66.0 python "$test" || exit 1
done
(cd kindle && go mod verify && go vet ./... && go test ./...)
```

Use Ruff for Python formatting and lint. Check each JavaScript file with Node, each shell entry point with `sh -n` and the optional Mac calendar source with `swiftc -typecheck agenda.swift`. Separate simulated browser results from real hardware evidence. Review changes to display power, authorization, storage and migration independently. Follow [security reporting](SECURITY.md) for sensitive findings.
