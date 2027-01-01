// Original drawings for wallpapers. Each one draws itself for a box whose
// shorter side is 600 units, so it fills any screen without stretching. Shapes
// share a few long paths, because the reader's engine is slow with many nodes.
var artworks = (function () {
  "use strict";
  var seed;
  function chance() {
    seed = (seed * 16807) % 2147483647;
    return seed / 2147483647;
  }
  function n(v) { return Math.round(v * 10) / 10; }
  function fill(color, d) { return '<path fill="' + color + '" d="' + d + '"/>'; }
  function stroke(color, width, d) {
    return '<path fill="none" stroke-linecap="round" stroke-linejoin="round" stroke="' + color +
      '" stroke-width="' + width + '" d="' + d + '"/>';
  }
  function box(x, y, w, h) { return "M" + n(x) + " " + n(y) + "h" + n(w) + "v" + n(h) + "h" + n(-w) + "z"; }
  function disc(x, y, r, ry) {
    ry = ry || r;
    return "M" + n(x - r) + " " + n(y) + "a" + n(r) + " " + n(ry) + " 0 1 0 " + n(2 * r) + " 0a" +
      n(r) + " " + n(ry) + " 0 1 0 " + n(-2 * r) + " 0z";
  }
  function line(points) {
    return "M" + points.map(function (p) { return n(p[0]) + " " + n(p[1]); }).join("L");
  }
  // A soft ridge from edge to edge, closed along the bottom.
  function hills(w, h, base, size, step, phase) {
    var points = [[0, h]];
    for (var x = 0; x <= w + step; x += step)
      points.push([x, base + Math.sin(x / 97 + phase) * size + Math.sin(x / 41 + phase * 3) * size * 0.35]);
    points.push([w, h]);
    return line(points) + "z";
  }
  function pine(x, y, tall) {
    var d = "M" + n(x) + " " + n(y - tall), wide = tall * 0.2, i;
    for (i = 1; i <= 4; i++)
      d += "L" + n(x + wide * i / 4) + " " + n(y - tall + tall * 0.23 * i) + "h" + n(-wide * 0.11);
    d += "L" + n(x + tall * 0.03) + " " + n(y + 4) + "h" + n(-tall * 0.06);
    for (i = 4; i >= 1; i--)
      d += "L" + n(x - wide * i / 4 + wide * 0.11) + " " + n(y - tall + tall * 0.23 * i) + "h" + n(-wide * 0.11);
    return d + "z";
  }
  function stars(w, h, count) {
    var small = "", large = "";
    for (var i = 0; i < count; i++) {
      var x = chance() * w, y = chance() * h;
      if (i % 6) small += box(x, y, 2.4, 2.4);
      else large += "M" + n(x) + " " + n(y - 7) + "l1.8 5.2 5.2 1.8-5.2 1.8-1.8 5.2-1.8-5.2-5.2-1.8 5.2-1.8z";
    }
    return fill("#ccc", small) + fill("#fff", large);
  }

  // In landscape the time stands at the lower left, so subjects keep right.
  // A number after a drawing says how far down its subject reaches in portrait.
  // The time then goes below that line instead of over it.
  return {
    fuji: ["Mountain", function (w, h) {
      var x = w * (w > h ? 0.6 : 0.5), top = h * 0.27, foot = h * 0.72, half = Math.max(w * 0.7, 420), i, y, mist = "", ridge = "";
      function slope(t) { return half * (0.09 + 0.91 * Math.pow(t, 1.45)); }
      var left = [], right = [], capLeft = [], capRight = [];
      for (i = 0; i <= 20; i++) {
        y = top + (foot - top) * i / 20;
        left.unshift([x - slope(i / 20), y]);
        right.push([x + slope(i / 20), y]);
        if (i <= 7) { capLeft.unshift([x - slope(i / 20), y]); capRight.push([x + slope(i / 20), y]); }
      }
      var low = top + (foot - top) * 0.35, reach = slope(0.35), teeth = [];
      for (i = 1; i < 12; i++)
        teeth.push([x + reach - reach * 2 * i / 12, low + (i % 2 ? -h * 0.055 : h * (0.02 + (i % 4) * 0.012))]);
      for (i = 0; i < 9; i++) {
        y = foot - h * 0.13 + i * h * 0.021;
        mist += box(-10, y, w + 20, 1.5 + i * 1.7);
      }
      seed = 11;
      for (i = -10; i < w + 40; i += 27) ridge += pine(i + chance() * 12, h * 0.86 + 16 + chance() * 10, 60 + chance() * 74);
      return fill("#e4e4e4", box(0, 0, w, h)) + fill("#fff", disc(x + w * 0.17, h * 0.23, 104)) +
        fill("#3c3c3c", line(left.concat(right)) + "z") + fill("#fff", line(capLeft.concat(capRight, teeth)) + "z") +
        fill("#e4e4e4", mist + box(0, foot, w, h)) + fill("#b4b4b4", hills(w, h, h * 0.79, 13, 20, 1)) +
        fill("#111", ridge + hills(w, h, h * 0.86, 7, 20, 4));
    }],
    waves: ["Waves", function (w, h) {
      var size = 75, out = fill("#fff", box(0, 0, w, h)), row = 0;
      for (var y = 10; y < h + size; y += size / 2, row++) {
        var paper = "", rings = "", tone = Math.round(150 - 140 * Math.min(1, y / h));
        for (var x = row % 2 ? 0 : -size; x < w + size; x += size * 2) {
          paper += disc(x, y, size);
          rings += disc(x, y, size) + disc(x, y, size - 7) + disc(x, y, size - 19) + disc(x, y, size - 26) +
            disc(x, y, size - 38) + disc(x, y, size - 45) + disc(x, y, size - 57);
        }
        out += fill("#fff", paper) + '<path fill-rule="evenodd" fill="rgb(' + [tone, tone, tone] + ')" d="' + rings + '"/>';
      }
      return out;
    }],
    moon: ["Full moon", function (w, h) {
      var x = w * 0.56, y = h * 0.3, r = 158;
      seed = 5;
      return fill("#141414", box(0, 0, w, h)) + stars(w, h * 0.62, 72) + fill("#141414", disc(x, y, r + 16)) +
        fill("#f4f4f4", disc(x, y, r)) +
        fill("#cfcfcf", disc(x - 62, y - 44, 38, 31) + disc(x + 38, y - 78, 24, 18) + disc(x + 72, y + 22, 40, 47) +
          disc(x - 22, y + 62, 48, 32) + disc(x - 104, y + 36, 17) + disc(x + 8, y - 8, 13)) +
        fill("#dedede", disc(x - 56, y - 40, 22, 17) + disc(x + 80, y + 28, 23, 27) + disc(x - 14, y + 66, 28, 17)) +
        fill("#707070", hills(w, h, h * 0.63, 30, 16, 2)) + fill("#444", hills(w, h, h * 0.72, 26, 16, 5)) +
        fill("#000", hills(w, h, h * 0.83, 20, 16, 0.5));
    }],
    pines: ["Pine forest", function (w, h) {
      var tones = ["#d2d2d2", "#ababab", "#7a7a7a", "#474747", "#111"], out = fill("#f3f3f3", box(0, 0, w, h));
      seed = 31;
      out += fill("#fff", disc(w * 0.3, h * 0.2, 62)) + stroke("#c4c4c4", 2, disc(w * 0.3, h * 0.2, 62));
      tones.forEach(function (tone, i) {
        var base = h * (0.41 + i * 0.135), d = hills(w, h, base, 15, 20, i * 2.1), tall = 74 + i * 34;
        for (var x = -20; x < w + 40; x += tall * 0.3)
          d += pine(x + chance() * tall * 0.17, base + 16, tall * (0.62 + chance() * 0.6));
        out += fill(tone, d);
      });
      return out;
    }],
    dunes: ["Dunes", function (w, h) {
      var out = fill("#efefef", box(0, 0, w, h)) + fill("#fff", disc(w * 0.72, h * 0.19, 58)) +
        stroke("#111", 3, disc(w * 0.72, h * 0.19, 58));
      function dune(peak, y, tone, shade, drop) {
        var p = w * peak, ripples = "";
        out += fill(tone, "M0 " + n(y + 60) + "Q" + n(p * 0.6) + " " + n(y + 46) + " " + n(p) + " " + n(y) + "Q" +
          n(p + (w - p) * 0.45) + " " + n(y + 74) + " " + w + " " + n(y + 40) + "V" + h + "H0z");
        out += fill(shade, "M" + n(p) + " " + n(y) + "Q" + n(p + (w - p) * 0.45) + " " + n(y + 74) + " " + w + " " + n(y + 40) +
          "V" + n(y + drop + 90) + "Q" + n(p + w * 0.1) + " " + n(y + drop + 40) + " " + n(p - w * 0.08) + " " + n(y + drop) +
          "Q" + n(p + w * 0.09) + " " + n(y + drop * 0.45) + " " + n(p) + " " + n(y) + "z");
        for (var i = 1; i < 7; i++)
          ripples += "M0 " + n(y + 60 + i * 21) + "Q" + n(p * 0.55) + " " + n(y + 47 + i * 23) + " " +
            n(p * (0.96 - i * 0.05)) + " " + n(y + 13 + i * 24);
        out += stroke("#8a8a8a", 1.6, ripples);
      }
      dune(0.36, h * 0.38, "#e2e2e2", "#a2a2a2", 150);
      dune(0.68, h * 0.52, "#fafafa", "#5e5e5e", 190);
      dune(0.3, h * 0.71, "#e9e9e9", "#1c1c1c", 230);
      return out;
    }],
    tiles: ["Tiles", function (w, h) {
      var size = 100, d = "", dots = "";
      seed = 44;
      for (var y = 0; y < h; y += size)
        for (var x = 0; x < w; x += size) {
          var a = size / 2;
          if (chance() < 0.5)
            d += "M" + (x + a) + " " + y + "a50 50 0 0 1-50 50M" + (x + size) + " " + (y + a) + "a50 50 0 0 0-50 50";
          else d += "M" + (x + a) + " " + y + "a50 50 0 0 0 50 50M" + x + " " + (y + a) + "a50 50 0 0 1 50 50";
          if (chance() < 0.16) dots += disc(x, y, 9);
        }
      return fill("#fff", box(0, 0, w, h)) + stroke("#111", 34, d) + stroke("#fff", 5, d) + fill("#8c8c8c", dots);
    }],
    rain: ["Rain", function (w, h) {
      var x = w > h ? Math.max(w * 0.72, 556) : w * 0.5, y = h * 0.42, r = 172, drops = "", rings = "", i;
      seed = 8;
      for (i = 0; i < 130; i++) {
        var a = chance() * (w + 120), b = chance() * h * 0.92, l = 22 + chance() * 34;
        drops += "M" + n(a) + " " + n(b) + "l" + n(-l * 0.3) + " " + n(l);
      }
      for (i = 0; i < 9; i++) {
        var u = chance() * w, v = h * (0.8 + chance() * 0.18), s = 22 + chance() * 34;
        rings += disc(u, v, s, s * 0.26) + disc(u, v, s * 0.5, s * 0.13);
      }
      var scallop = "";
      for (i = 0; i < 4; i++) scallop += "a" + r / 4 + " 24 0 0 0-" + r / 2 + " 0";
      return fill("#d9d9d9", box(0, 0, w, h)) + fill("#bcbcbc", box(0, h * 0.78, w, h)) +
        stroke("#777", 2.4, drops) + stroke("#666", 2, rings) +
        fill("#d9d9d9", "M" + n(x - r + 12) + " " + n(y + 6) + "h" + (2 * r - 24) + "l-52 " + n(h * 0.35) + "h" + -(2 * r - 128) + "z") +
        stroke("#111", 9, "M" + n(x) + " " + n(y - r - 20) + "V" + n(h * 0.72) + "a24 24 0 0 1-48 0") +
        fill("#111", "M" + n(x - r) + " " + n(y) + "a" + r + " " + r + " 0 0 1 " + 2 * r + " 0" + scallop + "z") +
        stroke("#d9d9d9", 3, "M" + n(x) + " " + n(y - r + 4) + "Q" + n(x - 78) + " " + n(y - 96) + " " + n(x - r / 2) + " " + n(y - 3) +
          "M" + n(x) + " " + n(y - r + 4) + "V" + n(y - 3) + "M" + n(x) + " " + n(y - r + 4) + "Q" + n(x + 78) + " " + n(y - 96) + " " + n(x + r / 2) + " " + n(y - 3));
    }, 0.765],
    books: ["Bookshelf", function (w, h) {
      var tones = ["#111", "#3a3a3a", "#6a6a6a", "#999", "#c6c6c6", "#fff"], groups = ["", "", "", "", "", ""],
        light = "", dark = "", shelves = "", tall = h / Math.round(h / 200);
      seed = 73;
      for (var y = tall; y < h + 5; y += tall) {
        shelves += box(0, y - 16, w, 16);
        for (var x = 6; x < w;) {
          var wide = 20 + chance() * 32, high = tall * (0.6 + chance() * 0.24), tone = Math.floor(chance() * 6);
          if (chance() < 0.07) { x += 34; continue; }
          var top = y - 16 - high, marks = box(x + 4, top + 16, wide - 8, 4) + box(x + 4, top + 26, wide - 8, 2) +
            box(x + 4, y - 40, wide - 8, 4) + (wide > 34 ? box(x + wide / 2 - 4, top + 46, 8, high * 0.36) : "");
          groups[tone] += box(x, top, wide, high);
          if (tone < 3) light += marks;
          else dark += marks;
          x += wide + 2.5;
        }
      }
      return fill("#e8e8e8", box(0, 0, w, h)) + groups.map(function (d, i) {
        return '<path fill="' + tones[i] + '" stroke="#111" stroke-width="2.5" d="' + d + '"/>';
      }).join("") + fill("#eee", light) + fill("#222", dark) + fill("#111", shelves);
    }],
    city: ["City at night", function (w, h) {
      var out = fill("#2e2e2e", box(0, 0, w, h));
      seed = 19;
      out += stars(w, h * 0.4, 40) + fill("#e9e9e9", disc(w * 0.24, h * 0.17, 46)) + fill("#2e2e2e", disc(w * 0.24 + 22, h * 0.17 - 12, 42));
      [["#6b6b6b", 0.36, "#8f8f8f"], ["#474747", 0.47, "#b9b9b9"], ["#0c0c0c", 0.6, "#fff"]].forEach(function (layer, depth) {
        var body = "", lit = "", cell = 14 + depth * 4;
        for (var x = -20; x < w;) {
          var cols = 3 + Math.floor(chance() * 4), wide = cols * cell + 12, top = h * (layer[1] + chance() * 0.17);
          body += box(x, top, wide, h - top);
          if (chance() < 0.4) body += box(x + wide / 2 - 2, top - 38, 4, 38);
          else if (chance() < 0.5) body += box(x + 10, top - 14, wide - 20, 14);
          for (var y = top + 14; y < h; y += cell * 1.5)
            for (var c = 0; c < cols; c++)
              if (chance() < 0.38) lit += box(x + 6 + c * cell + cell * 0.25, y, cell * 0.5, cell * 0.72);
          x += wide + (depth === 2 ? 9 : 2);
        }
        out += fill(layer[0], body) + fill(layer[2], lit);
      });
      return out;
    }],
    fern: ["Fern", function (w, h) {
      var out = fill("#f6f6f6", box(0, 0, w, h));
      function frond(x, y, long, lean, tone, vein) {
        var leaves = "", veins = "", stem = [];
        for (var i = 0; i <= 26; i++) {
          var t = i / 26, a = -Math.PI / 2 + lean * t, px = x + long * t * Math.sin(lean * t * 0.6), py = y - long * t * Math.cos(lean * t * 0.5);
          stem.push([px, py]);
          if (i < 3) continue;
          var size = long * 0.3 * Math.sin(Math.PI * Math.pow(1 - t, 0.72) * 0.93 + 0.12);
          [-1, 1].forEach(function (side) {
            var angle = a + side * 1.02, dx = Math.cos(angle) * size, dy = Math.sin(angle) * size, cx = -dy * 0.17, cy = dx * 0.17;
            leaves += "M" + n(px) + " " + n(py) + "q" + n(dx * 0.45 + cx) + " " + n(dy * 0.45 + cy) + " " + n(dx) + " " + n(dy) +
              "q" + n(-dx * 0.55 - cx) + " " + n(-dy * 0.55 - cy) + " " + n(-dx) + " " + n(-dy) + "z";
            veins += "M" + n(px) + " " + n(py) + "l" + n(dx * 0.8) + " " + n(dy * 0.8);
          });
        }
        out += fill(tone, leaves) + stroke(vein, 1.4, veins) + stroke(tone, 6, line(stem));
      }
      frond(w * 0.2, h * 1.06, h * 0.82, -0.35, "#cfcfcf", "#f6f6f6");
      frond(w * 0.85, h * 1.08, h * 0.9, 0.12, "#a3a3a3", "#f6f6f6");
      frond(w * 0.46, h * 1.04, h * 0.98, 0.3, "#1a1a1a", "#8a8a8a");
      return out;
    }],
    cat: ["Window cat", function (w, h) {
      var x = w > h ? Math.min(Math.max(w * 0.77, 616), w - 130) : w * 0.5, left = x - 235, sill = h * 0.68, top = h * 0.07, tall = sill - top, bars = "", curtain = "", i;
      seed = 61;
      for (i = 0; i < 5; i++) curtain += "M" + n(left - 58 + i * 17) + " " + n(top - 22) + "q" + (i % 2 ? 9 : -9) + " " + n(tall / 2) + " 0 " + n(tall + 14) +
        "M" + n(left + 460 + i * 17) + " " + n(top - 22) + "q" + (i % 2 ? 9 : -9) + " " + n(tall / 2) + " 0 " + n(tall + 14);
      bars = box(x - 5, top, 10, tall) + box(left, top + tall * 0.42, 470, 10);
      return fill("#dadada", box(0, 0, w, h)) + fill("#222", box(left, top, 470, tall)) +
        '<g transform="translate(' + n(left) + " " + n(top) + ')">' + stars(470, tall * 0.8, 40) + "</g>" +
        fill("#fff", disc(left + 345, top + tall * 0.2, 42)) +
        fill("#555", box(left, sill - tall * 0.16, 110, tall * 0.16) + box(left + 130, sill - tall * 0.24, 74, tall * 0.24) +
          box(left + 300, sill - tall * 0.2, 96, tall * 0.2) + box(left + 410, sill - tall * 0.12, 60, tall * 0.12)) +
        fill("#fff", bars) + stroke("#fff", 16, box(left, top, 470, tall)) + stroke("#111", 3, box(left - 9, top - 9, 488, tall + 18)) +
        fill("#f4f4f4", box(left - 70, top - 24, 92, tall + 16) + box(left + 448, top - 24, 92, tall + 16)) + stroke("#8c8c8c", 3, curtain) +
        '<svg x="' + n(x - 150) + '" y="' + n(sill - 268) + '" width="300" height="282" viewBox="0 0 34 32">' +
        drawPet("cat", "idle").replace(/^<svg[^>]*>/, "").replace(/<\/svg>$/, "") + "</svg>" +
        fill("#fff", box(0, sill + 8, w, 30)) + fill("#111", box(0, sill + 6, w, 4) + box(0, sill + 38, w, 4)) + fill("#b5b5b5", box(0, sill + 42, w, 14));
    }, 0.765],
    lighthouse: ["Lighthouse", function (w, h) {
      var x = w * 0.68, lamp = h * 0.27, foot = h * 0.72, sea = "", i;
      seed = 90;
      for (i = 0; i < 46; i++) {
        var y = h * 0.735 + Math.pow(i / 46, 1.3) * h * 0.27, a = chance() * w;
        sea += "M" + n(a) + " " + n(y) + "h" + n(26 + i * 2.4);
      }
      function edge(y) { return 26 + 22 * (y - lamp) / (foot - lamp); }
      function band(a, b) {
        a = lamp + 26 + (foot - lamp - 26) * a; b = lamp + 26 + (foot - lamp - 26) * b;
        return line([[x - edge(a), a], [x + edge(a), a], [x + edge(b), b], [x - edge(b), b]]) + "z";
      }
      return fill("#1b1b1b", box(0, 0, w, h)) + stars(w, h * 0.66, 64) +
        fill("#4b4b4b", line([[x, lamp], [-10, lamp - h * 0.2], [-10, lamp + h * 0.17]]) + "z" + line([[x, lamp], [w + 10, lamp - 34], [w + 10, lamp + 50]]) + "z") +
        fill("#9a9a9a", line([[x, lamp], [-10, lamp - h * 0.08], [-10, lamp + h * 0.07]]) + "z") +
        fill("#0a0a0a", box(0, h * 0.72, w, h)) + stroke("#7d7d7d", 3, sea) +
        fill("#fff", band(0, 1)) + fill("#2a2a2a", band(0.14, 0.32) + band(0.5, 0.68) + band(0.86, 1)) +
        fill("#fff", box(x - 20, lamp - 24, 40, 50)) + stroke("#111", 4, "M" + n(x - 7) + " " + n(lamp - 24) + "v50M" + n(x + 7) + " " + n(lamp - 24) + "v50") +
        fill("#e2e2e2", box(x - 38, lamp + 24, 76, 10) + line([[x - 30, lamp - 22], [x, lamp - 54], [x + 30, lamp - 22]]) + "z" + box(x - 2, lamp - 70, 4, 20)) +
        fill("#333", "M" + n(x - 190) + " " + n(h * 0.77) + "l52-34 40 8 34-30h132l40 26 60 4 90 50V" + n(h * 0.79) + "H" + n(x - 200) + "z");
    }, 0.765],
    contour: ["Contours", function (w, h) {
      var thin = "", thick = "";
      function peak(cx, cy, count, step, phase) {
        for (var i = 1; i <= count; i++) {
          var points = [];
          for (var a = 0; a < 54; a++) {
            var t = a * Math.PI / 27, r = i * step * (1 + 0.2 * Math.sin(2 * t + phase) + 0.1 * Math.sin(3 * t + phase * 2 + i * 0.05) + 0.045 * Math.sin(5 * t + i * 0.12));
            points.push([cx + r * Math.cos(t), cy + r * Math.sin(t) * 1.12]);
          }
          if (i % 5) thin += line(points) + "z";
          else thick += line(points) + "z";
        }
      }
      peak(w * 0.36, h * 0.34, Math.ceil((w + h) / 21), 19, 0.8);
      return fill("#fafafa", box(0, 0, w, h)) + stroke("#8a8a8a", 1.8, thin) + stroke("#222", 3.6, thick) +
        fill("#111", line([[w * 0.36, h * 0.34 - 9], [w * 0.36 + 9, h * 0.34 + 7], [w * 0.36 - 9, h * 0.34 + 7]]) + "z");
    }],
    planets: ["Planets", function (w, h) {
      var x = w * (w > h ? 0.68 : 0.52), y = h * 0.4, r = 128, bands = "", i, rings = "";
      seed = 37;
      for (i = -4; i < 5; i++) {
        var half = Math.sqrt(r * r - i * i * 676);
        if (i % 2) bands += "M" + n(x - half) + " " + n(y + i * 26) + "q" + n(half) + " 26 " + n(half * 2) + " 0";
      }
      for (i = 0; i < 3; i++) rings += disc(x, y, 206 + i * 20, 44 + i * 6);
      return fill("#141414", box(0, 0, w, h)) + stars(w, h, 110) +
        '<g transform="rotate(-16 ' + n(x) + " " + n(y) + ')">' + stroke("#8d8d8d", 9, rings) + fill("#e9e9e9", disc(x, y, r)) + stroke("#b4b4b4", 11, bands) +
        '<path fill="#141414" fill-opacity=".28" d="M' + n(x + 34) + " " + n(y - 123) + "a128 128 0 0 1-34 251a150 150 0 0 0 34-251z\"/>" +
        stroke("#dcdcdc", 9, "M" + n(x - 206) + " " + n(y) + "a206 44 0 0 0 412 0M" + n(x - 226) + " " + n(y) + "a226 50 0 0 0 452 0") + "</g>" +
        fill("#cfcfcf", disc(w * 0.17, h * 0.14, 34)) + fill("#a9a9a9", disc(w * 0.155, h * 0.13, 7) + disc(w * 0.185, h * 0.152, 10)) +
        fill("#777", disc(w * 0.86, h * 0.69, 21));
    }],
    camp: ["Campfire", function (w, h) {
      var x = w * (w > h ? 0.66 : 0.46), y = h * 0.72, back = "", front = "", i;
      seed = 52;
      for (i = -20; i < w + 40; i += 34) back += pine(i + chance() * 16, h * 0.68, 120 + chance() * 110);
      for (i = 0; i < 6; i++) front += pine(i < 3 ? w * 0.02 + i * 34 : w * 0.88 + (i - 3) * 34, h * 0.8, 250 + chance() * 110);
      return fill("#1c1c1c", box(0, 0, w, h)) + stars(w, h * 0.5, 70) + fill("#f2f2f2", disc(w * 0.8, h * 0.15, 40)) + fill("#1c1c1c", disc(w * 0.8 + 18, h * 0.15 - 10, 36)) +
        fill("#3a3a3a", back) + fill("#0c0c0c", front + box(0, h * 0.68, w, h)) +
        fill("#4a4a4a", disc(x + 40, y + 14, 230, 30)) +
        fill("#ececec", line([[x - 150, y], [x - 20, y - 158], [x + 66, y]]) + "z") + fill("#a6a6a6", line([[x - 20, y - 158], [x + 118, y - 20], [x + 66, y]]) + "z") +
        fill("#262626", line([[x - 62, y], [x - 20, y - 158], [x + 8, y]]) + "z") + stroke("#ececec", 3, "M" + n(x - 20) + " " + n(y - 158) + "l-7-16") +
        fill("#fff", "M" + n(x + 178) + " " + n(y + 6) + "c-34-20-22-50 0-84c4 20 14 22 18 8c22 28 30 56 4 76z") +
        fill("#9c9c9c", "M" + n(x + 184) + " " + n(y + 6) + "c-16-12-10-26 2-42c12 16 18 30 6 42z") +
        stroke("#d0d0d0", 10, "M" + n(x + 146) + " " + n(y + 14) + "l76-10M" + n(x + 146) + " " + n(y + 4) + "l76 12");
    }],
    koi: ["Koi pond", function (w, h) {
      var ripples = "", out = fill("#ededed", box(0, 0, w, h)), i;
      seed = 73;
      for (i = 0; i < 9; i++) for (var a = chance() * w, b = chance() * h, r = 24; r < 110; r += 26) ripples += disc(a, b, r, r * 0.62);
      out += stroke("#cfcfcf", 2, ripples);
      function pad(x, y, r, turn) {
        out += '<g transform="translate(' + n(x) + " " + n(y) + ") rotate(" + turn + ')">' + fill("#6e6e6e", "M0 0L" + r + " " + n(-r * 0.24) + "A" + r + " " + r + " 0 1 0 " + r + " " + n(r * 0.24) + "z") +
          stroke("#9a9a9a", 2, "M0 0L" + n(-r * 0.85) + " 0M0 0L" + n(-r * 0.5) + " " + n(r * 0.68) + "M0 0L" + n(-r * 0.5) + " " + n(-r * 0.68) + "M0 0L" + n(r * 0.2) + " " + n(r * 0.8) + "M0 0L" + n(r * 0.2) + " " + n(-r * 0.8)) + "</g>";
      }
      function fish(x, y, size, turn, dark) {
        out += '<g transform="translate(' + n(x) + " " + n(y) + ") rotate(" + turn + ") scale(" + size + ')">' +
          fill("#bdbdbd", "M20-26l-30-34 48 22zM20 26l-30 34 48-22z") +
          fill(dark ? "#2b2b2b" : "#fff", "M100 0C78-32 8-34-62-6L-122-34C-112-12-112 12-122 34L-62 6C8 34 78 32 100 0z") + stroke("#1d1d1d", 3, "M100 0C78-32 8-34-62-6L-122-34C-112-12-112 12-122 34L-62 6C8 34 78 32 100 0z") +
          fill(dark ? "#e8e8e8" : "#222", "M60-21c-16 18-34 16-46-5zM0 24c-6-20-34-20-46-12zM84-9c-8 8-8 12 0 18l12-9z") + fill(dark ? "#fff" : "#111", disc(80, -10, 3.4) + disc(80, 10, 3.4)) + "</g>";
      }
      fish(w * 0.6, h * 0.3, 1.5, -38, false);
      fish(w * 0.74, h * 0.55, 1.25, 142, true);
      if (w <= h) fish(w * 0.26, h * 0.5, 0.95, 64, false);
      pad(w * 0.9, h * 0.13, 84, 130); pad(w * 0.1, h * 0.1, 62, 20); pad(w * 0.95, h * 0.76, 58, 200); pad(w * 0.42, h * 0.08, 38, 80);
      return out;
    }],
    bonsai: ["Bonsai", function (w, h) {
      var x = w * (w > h ? 0.7 : 0.5), y = h * 0.66, out;
      seed = 19;
      out = fill("#f1f1f1", box(0, 0, w, h)) + fill("#d9d9d9", disc(x + 20, h * 0.33, 196)) +
        fill("#2a2a2a", "M" + n(x - 44) + " " + n(y) + "c26-40 44-66 14-112c-20-32-6-70 30-92l12 16c-24 18-32 42-14 68c30 44 12 84 24 120z") +
        stroke("#2a2a2a", 13, "M" + n(x - 2) + " " + n(y - 130) + "c30-12 60-10 96-40M" + n(x - 26) + " " + n(y - 96) + "c-34-6-58-24-92-22");
      function cloud(cx, cy, size) {
        var dark = "", light = "";
        for (var i = 0; i < 26; i++) {
          var a = chance() * Math.PI * 2, d = Math.sqrt(chance());
          dark += disc(cx + Math.cos(a) * d * size, cy + Math.sin(a) * d * size * 0.34, 13 + chance() * 9);
          if (i % 3 === 0) light += disc(cx + Math.cos(a) * d * size * 0.8, cy - 6 + Math.sin(a) * d * size * 0.2, 4 + chance() * 4);
        }
        out += fill("#333", dark) + fill("#7d7d7d", light);
      }
      cloud(x + 14, y - 226, 96); cloud(x + 112, y - 172, 66); cloud(x - 128, y - 118, 72); cloud(x - 60, y - 178, 58);
      return out + fill("#4d4d4d", "M" + n(x - 118) + " " + n(y) + "h236l-22 56h-192z") + fill("#1f1f1f", box(x - 128, y - 6, 256, 14) + box(x - 84, y + 56, 26, 10) + box(x + 58, y + 56, 26, 10)) +
        fill("#c4c4c4", box(0, y + 66, w, 6));
    }, 0.76],
    lamp: ["Late desk", function (w, h) {
      var x = w * (w > h ? 0.74 : 0.56), y = h * 0.68, books = "", tones = ["#d8d8d8", "#8b8b8b", "#f4f4f4", "#5f5f5f"], out, i;
      out = fill("#262626", box(0, 0, w, h)) + fill("#4c4c4c", line([[x - 46, y - 262], [x - 270, y], [x + 116, y]]) + "z") + fill("#6b6b6b", line([[x - 46, y - 262], [x - 190, y], [x + 42, y]]) + "z") +
        stroke("#e6e6e6", 9, "M" + n(x + 128) + " " + n(y - 6) + "L" + n(x + 60) + " " + n(y - 150) + "L" + n(x - 18) + " " + n(y - 276)) +
        fill("#fff", disc(x - 46, y - 258, 17)) + fill("#f0f0f0", "M" + n(x - 100) + " " + n(y - 248) + "l34-64 58 6 22 66z") + fill("#e6e6e6", disc(x + 60, y - 150, 10) + "M" + n(x + 84) + " " + n(y) + "q44-26 88 0z");
      for (i = 0; i < 4; i++) out += fill(tones[i], box(x - 214 + (i % 2) * 12, y - 24 - i * 24, 128 - i * 7, 22));
      return out + fill("#fff", "M" + n(x - 60) + " " + n(y) + "v-34h44v34zM" + n(x - 16) + " " + n(y - 28) + "h13v18h-13z") + stroke("#a8a8a8", 3, "M" + n(x - 48) + " " + n(y - 44) + "q-8-12 0-22t0-22M" + n(x - 30) + " " + n(y - 44) + "q-8-12 0-22t0-22") +
        fill("#0f0f0f", box(0, y, w, h - y)) + fill("#d2d2d2", box(0, y, w, 5));
    }, 0.72]
  };
}());
function drawArt(name, width, height) {
  // The drawing uses 600 design units. Its output uses the full view.
  var scale = 600 / Math.min(width, height), w = Math.round(width * scale), h = Math.round(height * scale);
  return '<svg xmlns="http://www.w3.org/2000/svg" width="' + width + '" height="' + height + '" viewBox="0 0 ' + w + " " + h +
    '" preserveAspectRatio="xMidYMid slice" aria-hidden="true">' + artworks[name][1](w, h) + "</svg>";
}
