"""Draw the PNG files from the SVG artwork. Needs Playwright and Georgia."""

import json
import struct
import zlib
from pathlib import Path

from playwright.sync_api import sync_playwright

HERE = Path(__file__).resolve().parent
PIXELS = """async svg => {
  const image = new Image(); image.src = 'data:image/svg+xml;base64,' + btoa(svg);
  await image.decode();
  const c = document.createElement('canvas'); c.width = 477; c.height = 729;
  const x = c.getContext('2d'); x.drawImage(image, 0, 0, 477, 729);
  const d = x.getImageData(0, 0, 477, 729).data, out = [];
  for (let i = 0; i < d.length; i += 4) out.push(Math.round(d[i] / 17) * 17);
  return JSON.stringify(out);
}"""


def gray(values, width, height):
    """Sixteen shades is all the e-ink screen shows, and keeps the tile small."""

    def chunk(kind, data):
        body = kind + data
        return struct.pack(">I", len(data)) + body + struct.pack(">I", zlib.crc32(body))

    rows = b"".join(
        b"\0" + bytes(values[y * width : (y + 1) * width]) for y in range(height)
    )
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 0, 0, 0, 0))
        + chunk(b"IDAT", zlib.compress(rows, 9))
        + chunk(b"IEND", b"")
    )


with sync_playwright() as p:
    browser = p.chromium.launch()
    page = browser.new_page(viewport={"width": 1024, "height": 1024})
    for name in ("icon", "icon-small"):
        page.set_content(
            "<style>body{margin:0}svg{display:block;width:1024px}</style>"
            + (HERE / f"{name}.svg").read_text()
        )
        page.screenshot(path=HERE / f"{name}.png", omit_background=True)
    for name in ("tile", "tile-old"):
        values = json.loads(page.evaluate(PIXELS, (HERE / f"{name}.svg").read_text()))
        (HERE / f"{name}.png").write_bytes(gray(values, 477, 729))
    browser.close()
