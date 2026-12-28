"""Local, trusted-network E Ink desk. Only paired readers can query Mac sources."""

import json
import re
import sys
import threading
import time
from datetime import datetime
from functools import lru_cache
from http.cookies import CookieError, SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlencode
from urllib.request import Request, urlopen
from zoneinfo import ZoneInfo

import agenda
import kitestring
import pairing

DATA = Path.home() / "Library/Application Support/KindleDesk"
CONFIG = DATA / "config.json"
settings = json.loads(CONFIG.read_text()) if CONFIG.exists() else {}
zone = ZoneInfo(settings["timezone"]) if settings.get("timezone") else None
static = {
    "/": "index.html",
    "/recover": "recover.html",
    "/recover.js": "recover.js",
    "/desk.js": "desk.js",
    "/desk.css": "desk.css",
    "/screens.js": "screens.js",
    "/display.js": "display.js",
    "/views.css": "views.css",
    "/quotes.js": "quotes.js",
    "/faces.js": "faces.js",
    "/wallpapers.js": "wallpapers.js",
    "/views.js": "views.js",
    "/now.js": "now.js",
    "/pets.js": "pets.js",
    "/sync.js": "sync.js",
}


def clock():
    local = datetime.now(zone) if zone else datetime.now().astimezone()
    return {"offset": int(local.utcoffset().total_seconds()), "epoch": int(time.time())}


@lru_cache(4)
def forecast(kind, period):
    query = {
        "latitude": float(settings["latitude"]),
        "longitude": float(settings["longitude"]),
        "timezone": settings.get("timezone", "auto"),
    }
    if kind == "/weather":
        url = "https://api.open-meteo.com/v1/forecast?"
        query.update(
            current="temperature_2m,weather_code",
            daily="sunrise,sunset,precipitation_probability_max",
            forecast_days=2,
        )
    else:
        url = "https://air-quality-api.open-meteo.com/v1/air-quality?"
        query.update(current="us_aqi")
    with urlopen(
        Request(
            url + urlencode(query, safe=","),
            headers={"User-Agent": "Mozilla/5.0 KindleDesk/2"},
        ),
        timeout=8,
    ) as response:
        raw = json.loads(response.read(2000000))
        if kind == "/air":
            return {"current": {k: raw["current"][k] for k in ["us_aqi", "time"]}}
        return {
            "current": {"temperature_2m": raw["current"]["temperature_2m"]},
            "daily": {
                k: raw["daily"][k]
                for k in ["time", "sunrise", "sunset", "precipitation_probability_max"]
            },
        }


calendar_lock = threading.Lock()
cached = None


def calendar_data():
    global cached
    with calendar_lock:
        now = int(time.time())
        if (
            cached
            and 0 <= now - cached["checked"] < 180
            and ("until" not in cached or now < cached["until"])
        ):
            return cached
        limit = agenda.window_end(now)
        result = agenda.snapshot(window=(now, limit))
        if result["status"] == "ok":
            data = {
                "status": "ok",
                "asof": now,
                "intervals": result["intervals"],
                "source": "Mac Calendar",
                # EventKit queries through the end of tomorrow in the Mac's zone.
                "until": limit,
            }
        else:
            data = {"status": "unavailable", "intervals": []}
            try:
                snap = json.loads((DATA / "google-busy.json").read_text())
                stamp, until = snap["asof"], snap["until"]
                if (
                    isinstance(snap["intervals"], list)
                    and type(stamp) is int
                    and type(until) is int
                    and stamp <= now < until <= stamp + 172800
                ):
                    slots = []
                    for a, b in snap["intervals"]:
                        if (
                            type(a) is not int
                            or type(b) is not int
                            or not 0 <= a < b <= 253402300799
                        ):
                            raise ValueError
                        if b > now and a < until:
                            slots.append([max(stamp, a), min(until, b)])
                    data = {
                        "status": "snapshot",
                        "intervals": agenda.merged_intervals(slots),
                        "source": "Google Calendar",
                        "asof": stamp,
                        "until": until,
                    }
            except (OSError, ValueError, TypeError, KeyError):
                pass
        # The two endpoints can fall on opposite sides of a clock change.
        if "asof" in data:
            offsets = {}
            for epoch in {
                data["asof"],
                data["until"],
                now,
                *(x for row in data["intervals"] for x in row),
            }:
                try:
                    local = (
                        datetime.fromtimestamp(epoch, zone)
                        if zone
                        else datetime.fromtimestamp(epoch).astimezone()
                    )
                    offsets[str(epoch)] = int(local.utcoffset().total_seconds())
                except (OverflowError, OSError, ValueError):
                    continue
            data["offsets"] = offsets
        cached = dict(data, checked=now)
        return cached


# A stale page must not displace an active display. No lease grants feed access.
panel_lock = threading.Lock()
panel_leases = {}
MAX_PANELS = 16


def panel_state(action, key):
    with panel_lock:
        now = time.monotonic()
        for expired in [k for k, expiry in panel_leases.items() if expiry <= now]:
            del panel_leases[expired]
        if action == "pulse" and (
            key in panel_leases or len(panel_leases) < MAX_PANELS
        ):
            panel_leases[key] = now + 24
        elif action == "exit":
            panel_leases.pop(key, None)
        return int(key in panel_leases)


class Desk(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def setup(self):
        super().setup()
        self.connection.settimeout(10)

    def reply(self, status, data, mime="application/json", cookie=None):
        body = data if isinstance(data, bytes) else json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", mime + "; charset=utf-8")
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Frame-Options", "DENY")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Content-Length", str(len(body)))
        if cookie is not None:
            self.send_header(
                "Set-Cookie",
                f"reader={cookie}; HttpOnly; SameSite=Strict; Path=/; Max-Age={31536000 if cookie else 0}",
            )
        self.end_headers()
        self.wfile.write(body)

    def allowed(self):
        addr, port = self.server.server_address[:2]
        host = self.headers.get("Host")
        names = [addr] + (["localhost"] if addr == "127.0.0.1" else [])
        local_name = getattr(self.server, "local_name", "")
        if local_name:
            names.append(local_name)
        return (
            host in [f"{n}:{port}" for n in names]
            and self.headers.get("Origin", "http://" + host) == "http://" + host
        )

    def reader(self):
        jar = SimpleCookie()
        try:
            jar.load(self.headers.get("Cookie", ""))
            return jar["reader"].value if "reader" in jar else None
        except (ValueError, TypeError, CookieError):
            return None

    def do_POST(self):
        if not self.allowed() or self.headers.get("X-Desk") != "1":
            return self.reply(403, {})
        if self.path in ("/panel/pulse", "/panel/check", "/panel/exit"):
            if self.headers.get("Content-Length") != "32":
                return self.reply(400, {})
            key = self.rfile.read(32)
            if not re.fullmatch(b"[a-f0-9]{32}", key):
                return self.reply(400, {})
            return self.reply(200, panel_state(self.path.split("/")[-1], key))
        if self.path == "/forget":
            try:
                pairing.disconnect(self.reader())
            except (OSError, TypeError, ValueError):
                return self.reply(503, {})
            return self.reply(200, {}, cookie="")
        if self.path != "/pair" or self.headers.get("Content-Length") != "8":
            return self.reply(400, {})
        code = self.rfile.read(8).decode("ascii", "replace")
        token = pairing.exchange(code)
        return self.reply(200, {}, cookie=token) if token else self.reply(403, {})

    def do_GET(self):
        if not self.allowed():
            return self.reply(403, {})
        path = self.path.split("?")[0]
        try:
            if path in static:
                name = static[path]
                body = Path(__file__).with_name(name).read_bytes()
                if path == "/views.css":
                    body += Path(__file__).with_name("screens.css").read_bytes()
                if path == "/":
                    stamp = clock()
                    body = body.replace(
                        b"<!--desk-clock-->", str(stamp["offset"]).encode()
                    ).replace(b"<!--desk-epoch-->", str(stamp["epoch"]).encode())
                return self.reply(
                    200,
                    body,
                    {"css": "text/css", "html": "text/html", "js": "text/javascript"}[
                        name.split(".")[-1]
                    ],
                )
            if path == "/clock":
                return self.reply(
                    200, dict(clock(), location=bool(settings.get("timezone")))
                )
            if path in ("/weather", "/air"):
                if "latitude" not in settings:
                    return self.reply(404, {})
                return self.reply(200, forecast(path, int(time.time() / 1800)))
            if path in ("/timer", "/busy"):
                if self.headers.get("X-Desk") != "1" or not pairing.valid(
                    self.reader()
                ):
                    return self.reply(401, {})
                if path == "/busy":
                    data = calendar_data()
                else:
                    data = dict(kitestring.snapshot(), asof=int(time.time()))
                if not pairing.valid(self.reader()):
                    return self.reply(401, {})
                return self.reply(200, data)
            return self.reply(404, {})
        except (BrokenPipeError, ConnectionResetError):
            return
        except (
            OSError,
            ValueError,
            KeyError,
            TypeError,
            OverflowError,
            RecursionError,
        ) as exc:
            print(type(exc).__name__, file=sys.stderr)
            return self.reply(502, {"status": "unavailable"})


if __name__ == "__main__":
    ThreadingHTTPServer(
        (
            sys.argv[1] if len(sys.argv) > 1 else "127.0.0.1",
            int(sys.argv[2]) if len(sys.argv) > 2 else 8787,
        ),
        Desk,
    ).serve_forever()
