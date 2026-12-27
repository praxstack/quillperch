"""One local read for an explicitly enabled Mac source. Output has no titles."""

import json
import sys
import time
from pathlib import Path


def read(scope):
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    if scope == "busy":
        import desk

        source = desk.calendar_data()
        keys = ("status", "checked", "intervals", "source", "asof", "until")
        return {key: source[key] for key in keys if key in source}
    if scope == "timer":
        import kitestring

        source = kitestring.snapshot()
        return {
            "status": source["status"],
            "kind": source["kind"],
            "remaining": source["remaining"],
            "asof": int(time.time()),
        }
    raise ValueError("Unknown source")


if __name__ == "__main__":
    print(json.dumps(read(sys.argv[1]), allow_nan=False))
