"""Read the built-in quotes and wallpapers out of the page scripts.

quotes.js and wallpapers.js are the only source. build.py calls export() so the
pixel tool lists what the page offers. Run this file to print the JSON.
"""

import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent.parent


def block(text, start, end):
    """The lines between two markers, each of which must be there."""
    _, found, rest = text.partition(start)
    body, closed, _ = rest.partition(end)
    if not found or not closed:
        raise ValueError(f"Cannot find {start!r}")
    return body


def quotes(text):
    rows, name, number = [], None, 0
    for line in block(text, "var prompts = {\n", "\n};").splitlines():
        if match := re.fullmatch(r"  ([a-z]+): \[", line):
            name, number = match[1], 0
        elif re.fullmatch(r"  \],?", line):
            name = None
        elif name and re.fullmatch(r'    ".*",?', line):
            number += 1
            words, _, by = json.loads(line.strip().rstrip(",")).partition("|")
            rows.append(
                {"id": f"{name}-{number}", "text": words, "by": by, "set": name}
            )
        else:
            raise ValueError(f"Cannot read this line of quotes.js: {line}")
    return rows


def wallpapers(text):
    body = block(text, "\n  return {\n", "\n  };\n}());")
    rows = re.findall(
        r'^    ([a-z][a-z0-9-]*): \["([^"\\]+)", function', body, re.MULTILINE
    )
    if len(rows) != len(re.findall(r"^    \S", body, re.MULTILINE)) / 2:
        raise ValueError("Cannot read every drawing in wallpapers.js")
    return [{"id": "builtin:" + key, "name": name} for key, name in rows]


def export():
    library = {
        "quotes": quotes((ROOT / "quotes.js").read_text("utf-8")),
        "wallpapers": wallpapers((ROOT / "wallpapers.js").read_text("utf-8")),
    }
    return json.dumps(library, ensure_ascii=False).encode()


if __name__ == "__main__":
    print(export().decode())
