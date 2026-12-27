# Quillperch · Hosted preview

A quiet study dashboard with four priorities, a local focus timer, revision cards, a weekly summary and an evening journal. Choose a pixel pet, a clock face and a daily line. This source preview runs in a browser. It has no account requirement. The Mac must be reachable for a fresh page load.

## Try it privately

On a Mac with Python 3.11 or newer, open Terminal in this folder and run `python3 desk.py`. Open [the local desk](http://127.0.0.1:8787/) on the same computer. Stop with Control-C. No pairing, weather configuration or Calendar access is needed. A fresh browser profile starts with empty priorities and seven example revision cards.

Tap a row to edit. Tap its square to mark it. Choose 25 or 50 minutes and Start. Break runs for five minutes. The local timer records completed focus sessions without sounding an alarm. Reflect & plan saves the evening entry and the next day’s list.

**Faces** selects Digital, Analogue or Combined, 12 or 24 hour labels, daily quotes and orientation. Choose Left or Right for landscape. Return via Faces → Portrait. Themes controls the layout and pet. Desk mode uses available browser capabilities. Use Exit desk to return. Fullscreen and wake lock depend on the browser. A device may still sleep.

## On a reader

For a browser on the same trusted, private Wi-Fi, start the server with `python3 desk.py YOUR_MAC_WIFI_IPV4`, replacing the final argument with the Mac’s current Wi-Fi address. Open that address using HTTP on port 8787. Do not expose this service to the internet. The optional hardware guide in `kindle/README.md` applies only to an already configured reader. No boot changes or device modification tools are included. Native keyboard behavior in landscape needs hardware verification.

**Your data stays in that browser profile at that exact address.** Changing protocol, host or port can hide previous work. Never open a former address now owned by another device. Back up unsaved drafts first. After verifying the original host, visit the same origin with `/recover` appended to download the saved desk privately where supported. The separate Mac pilot can import a supported export into a new desk. Do not clear the profile.

## Privacy and limits

The network version uses plain HTTP. Keep it on a trusted network. Other clients on that network can load the public interface. Mac busy intervals and timer status require pairing. A network observer could intercept sensitive traffic. For a private preview use loopback only. Local settings are read from the current account’s KindleDesk application support folder. If location was previously configured, weather requests send coordinates to Open-Meteo. Use a fresh test account for an isolated preview.

This is a hosted preview for evaluation. The Mac app and experimental offline reader are separate packages. This archive contains only the hosted version. See `SECURITY.md` and `CONTRIBUTING.md` in the extracted folder. Project code uses Apache 2.0 (see `LICENSE`). XGB retains its own terms in `third_party/XGB-LICENSE`. This independent project has no manufacturer endorsement.
