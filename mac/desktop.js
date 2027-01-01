// Mac-only presentation. The shared desk still owns every edit and clock.
// Two layouts share one page. "kindle" is the reader page and its own styles.
// "wide" rearranges the same nodes for a desk monitor. Every change that
// widen() makes goes through the journal, so narrow() can put it all back.
(function () {
  "use strict";
  var body = document.body,
    root = document.documentElement,
    layout = window.deskLayout === "wide" ? "wide" : "kindle",
    upright = window.deskUpright !== false,
    wide = false;
  var journal = [];
  function move(parent, child, before) {
    var home = child.parentNode,
      next = child.nextSibling;
    parent.insertBefore(child, before || null);
    journal.push(function () {
      if (home) home.insertBefore(child, next);
      else child.remove();
    });
  }
  function take(child) {
    var home = child.parentNode,
      next = child.nextSibling;
    child.remove();
    journal.push(function () {
      home.insertBefore(child, next);
    });
  }
  function set(target, key, value) {
    var old = target[key];
    target[key] = value;
    journal.push(function () {
      target[key] = old;
    });
  }
  var hero = el("hero"),
    scene = document.createElement("canvas");
  scene.width = 160;
  scene.height = 240;
  scene.setAttribute("aria-hidden", "true");
  var ctx = scene.getContext("2d");
  var skies = {
    night: [
      "#111832",
      "#282d60",
      "#635491",
      "#cd8093",
      "#ffbe91",
      "#805b8a",
      "#463c71",
      "#292956",
      "#141936",
      "#ffdf9a",
    ],
    evening: [
      "#312654",
      "#824781",
      "#e47678",
      "#ffb072",
      "#ffdf9b",
      "#a15c78",
      "#613d68",
      "#382e55",
      "#211f3c",
      "#ffdf89",
    ],
    morning: [
      "#255581",
      "#6398ba",
      "#f4bbae",
      "#ffce98",
      "#ffe4ab",
      "#bd8893",
      "#766985",
      "#3c4865",
      "#202e4d",
      "#ffedab",
    ],
    study: [
      "#184779",
      "#3884b4",
      "#83c5d4",
      "#c8e4d2",
      "#fbe9be",
      "#72a7b1",
      "#407893",
      "#245671",
      "#17344f",
      "#ffe59b",
    ],
  };
  // Theme cards show the original 160 columns. A wide window repeats the hills
  // and trees, every second time mirrored, so there is never a seam.
  function landscape(ctx, period, span) {
    span = span || 160;
    var open = span > 160;
    function tiles(draw) {
      for (var t = 0; t * 160 < span; t++) draw(t);
    }
    function place(t, x) {
      return t * 160 + (t % 2 ? 160 - x : x);
    }
    var colors = skies[period] || skies.night;
    var night = colors === skies.night,
      seed = 27;
    function random() {
      seed = (seed * 16807) % 2147483647;
      return seed / 2147483647;
    }
    function box(x, y, w, h, c) {
      ctx.fillStyle = c;
      ctx.fillRect(x, y, w, h);
    }
    var grad = ctx.createLinearGradient(0, 0, 0, 167);
    [0, 0.48, 0.74, 0.93, 1].forEach(function (s, i) {
      grad.addColorStop(s, colors[i]);
    });
    box(0, 0, span, 240, grad);
    for (var i = 0; i < 88 * (span / 160); i++) {
      var x = Math.floor(random() * span),
        y = Math.floor(random() * 135);
      if (open ? x < span * 0.45 && y > 12 && y < 122 : x > 29 && x < 131 && y < 97) continue;
      if (!night && period !== "evening") continue;
      box(x, y, 1, 1, i % 3 ? "#ffffff77" : "#fff4d4");
      if (i % 10 === 0) {
        box(x - 1, y, 3, 1, "#ffe4ad");
        box(x, y - 1, 1, 3, "#ffe4ad");
      }
    }
    for (y = -12; y <= 12; y++)
      for (x = -12; x <= 12; x++) {
        if (
          x * x + y * y <= 139 &&
          (!night || (x - 5) * (x - 5) + (y + 4) * (y + 4) > 102)
        )
          box((open ? Math.round(span * 0.39) : 126) + x, 104 + y, 1, 1, colors[9]);
      }
    for (i = 0; i < 22 * (span / 160); i++) {
      x = Math.floor(random() * (span + 30)) - 30;
      y = 109 + Math.floor(random() * 46);
      box(x, y, 8 + Math.floor(random() * 29), 1, "#ffdfc345");
      if (i % 3 === 0) box(x + 5, y - 1, 12, 1, "#ffdfc338");
    }
    function ridge(shape, c) {
      var points = [];
      tiles(function (t) {
        var part = shape.map(function (p) { return [place(t, p[0]), p[1]]; });
        points = points.concat(t % 2 ? part.reverse() : part);
      });
      for (var j = 1; j < points.length; j++) {
        var a = points[j - 1],
          b = points[j];
        for (var k = a[0]; k < b[0]; k++) {
          var h = Math.floor(
            a[1] +
              ((b[1] - a[1]) * (k - a[0])) / (b[0] - a[0]) +
              random() * 1.6,
          );
          box(k, h, 1, 240 - h, c);
        }
      }
    }
    ridge(
      [
        [0, 135],
        [14, 126],
        [27, 139],
        [44, 128],
        [59, 147],
        [90, 154],
        [110, 140],
        [119, 145],
        [139, 124],
        [160, 139],
      ],
      colors[5],
    );
    ridge(
      [
        [0, 141],
        [18, 145],
        [34, 135],
        [54, 151],
        [76, 161],
        [102, 155],
        [133, 139],
        [147, 145],
        [160, 137],
      ],
      colors[6],
    );
    function pine(x, y, h, c) {
      box(x, y - h, 1, h, c);
      for (var j = 3; j < h; j++) {
        var w = Math.floor(j * 0.19 * (0.72 + (j % 5) * 0.1) + random());
        box(x - w, y - h + j, w * 2 + 1, 1, c);
      }
    }
    for (x = 0; x < span; x += 2)
      pine(
        x,
        170,
        Math.floor(6 + Math.abs((x % 160) - 80) * 0.21 + random() * 9),
        colors[7],
      );
    box(0, 170, span, 18, colors[7]);
    for (i = 0; i < 26 * (span / 160); i++) {
      x = Math.floor(random() * (span - 13));
      y = Math.floor(163 + random() * 9);
      box(x, y, 2, 1, colors[9]);
    }
    tiles(function (n) {
      [2, 12, 22, 34, 142, 153, 159].forEach(function (t) {
        pine(place(n, t), 183, Math.floor(21 + random() * 40), colors[8]);
      });
    });
    box(0, 181, span, 59, colors[8]);
    box(0, 181, span, 1, colors[6]);
    for (i = 0; i < 44 * (span / 160); i++)
      box(
        Math.floor(random() * span),
        183 + Math.floor(random() * 4),
        2 + Math.floor(random() * 8),
        1,
        colors[7],
      );
    for (i = 0; i < 12; i++) {
      x = Math.floor(random() * 14) + Math.floor(i / 6) * 140;
      box(x, 179 - Math.floor(random() * 3), 2, 2, colors[9]);
    }
  }
  var painted;
  function paintScene() {
    // One drawn dot is a 240th of the window height, whatever its shape.
    var span = window.innerWidth < 800 ? 160 :
        Math.min(720, Math.max(161, Math.round((240 * window.innerWidth) / window.innerHeight))),
      next = body.dataset.period + span;
    if (painted === next) return;
    painted = next;
    if (scene.width !== span) scene.width = span;
    landscape(ctx, body.dataset.period, span);
  }
  if (window.deskSolid) root.setAttribute("data-solid", "");
  if (window.deskContrast) root.setAttribute("data-contrast", "");
  window.addEventListener("resize", function () {
    if (wide && (state.theme === "pixel" || state.theme === "auto")) paintScene();
    // A smaller window must not leave the field in use out of sight.
    var focused = document.activeElement;
    if (wide && el("panel").contains(focused)) focused.scrollIntoView({ block: "nearest" });
  });
  var icons = {
    faces: "M12 3a9 9 0 1 0 .01 0 M12 7v5l4 2",
    theme: "M3 5h18v14H3z M3 15l5-5 5 5 3-3 5 5 M16 8h.1",
    display: "M10 4H4v16h6 M9 12h12 M16 7l5 5-5 5",
    due: "M3 5h7l2 2 2-2h7v14h-7l-2 2-2-2H3z M12 7v14",
    planning: "M5 19l1-5L17 3l4 4-11 11z M14 6l4 4 M4 21h16",
    minutes: "M5 19v-6 M12 19V5 M19 19V9",
    capture: "M12 5v14 M5 12h14",
    agenda: "M3 6h18v15H3z M3 10h18 M8 3v5 M16 3v5",
    start: "M6 4l13 8-13 8z",
  };
  function icon(key) {
    return (
      '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="' +
      icons[key] +
      '"/></svg>'
    );
  }
  function make(tag, className, text) {
    var x = document.createElement(tag);
    if (className) x.className = className;
    if (text != null) x.textContent = text;
    return x;
  }
  var home = el("home"),
    saved = el("connect"),
    meter = make("div"),
    label = make("div"),
    clock = make("div"),
    track = make("div"),
    grid = make("div"),
    card = make("div", "card"),
    addition = make("div", "card"),
    settingsTitle = make("h1", "", "Clock and display");
  meter.id = "progress";
  meter.setAttribute("aria-hidden", "true");
  meter.innerHTML = "<i></i>".repeat(4);
  label.id = "greeting";
  clock.id = "deskTime";
  track.id = "dayTrack";
  track.setAttribute("aria-hidden", "true");
  track.innerHTML = "<i></i><i></i><i></i><b></b>";
  grid.id = "reviewGrid";
  function savedState() {
    saved.toggleAttribute("data-warning", saved.textContent !== "Saved here");
  }
  savedState();
  new MutationObserver(savedState).observe(saved, { childList: true });
  el("answer").tabIndex = -1;
  [
    ["faceOptions", "Watch face"],
    ["formatOptions", "Time format"],
    ["rotationOptions", "Orientation"],
    ["quoteOptions", "Daily quote"],
    ["choices", "Theme"],
  ].forEach(function (item) {
    el(item[0]).setAttribute("role", "group");
    el(item[0]).setAttribute("aria-label", item[1]);
  });

  function arrange() {
    var header = document.querySelector("header"),
      heading = el("priorities").querySelector("h2");
    [scene, label, clock, track].forEach(function (item) {
      move(hero, item, item === scene ? hero.firstChild : null);
    });
    move(header, el("date"), header.firstChild);
    ["peerSync", "connect", "faces", "theme", "display"].forEach(function (id) {
      move(header, el(id));
    });
    move(home.querySelector("nav"), el("agenda"));
    take(el("feed"));
    move(el("controls"), el("start"));
    set(heading.lastChild, "textContent", "Today’s priorities");
    move(el("rows").parentNode, meter, el("rows"));
    // Shared code still finds the review nodes by ID inside the grid.
    ["subject", "question", "answer", "reveal", "grade", "cardTools"].forEach(function (id) {
      move(card, el(id));
    });
    move(addition, el("addcard").previousElementSibling);
    move(addition, el("addcard"));
    move(grid, card);
    move(grid, addition);
    move(el("review"), grid);
    move(el("watches"), settingsTitle, el("watches").firstChild);
    move(el("themes"), el("routine"), el("choices").nextSibling);
    move(el("themes"), el("petChoice"), el("routine"));
    set(
      el("themes").querySelector("p"),
      "textContent",
      "Themes apply right away. Your timer keeps running.",
    );
  }

  function petArt() {
    var template = document.createElement("template");
    template.innerHTML = drawPet(state.pet, "idle");
    return template.content.firstChild;
  }
  function sceneArt(period) {
    var small = document.createElement("canvas");
    small.width = 160;
    small.height = 240;
    landscape(small.getContext("2d"), period);
    return small;
  }
  var descriptions = {
    quiet: "Paper, ink and open space around the time.",
    press: "A daily masthead, serif type and double rules.",
    clean: "A clear planner with task cards and a crisp timer.",
    pixel: "Your companion in the mountains, day and night.",
    auto: "Morning brief, daytime focus, then evening review.",
  };
  function decorateThemes() {
    Array.from(el("choices").children).forEach(function (button, i) {
      if (!themes[i] || button.querySelector(".pv")) return;
      var key = themes[i][0],
        preview = make("span", "pv pv-" + key),
        art = make("span", "pv-art"),
        work = make("span", "pv-work"),
        note = button.querySelector("small");
      preview.setAttribute("aria-hidden", "true");
      if (key === "pixel") {
        art.append(sceneArt("night"), make("span", "pv-pet"));
        art.lastChild.append(petArt());
      }
      if (key === "auto")
        art.append(sceneArt("morning"), sceneArt("study"), sceneArt("evening"));
      art.append(make("span", "pv-time", el("digits").textContent));
      work.innerHTML = "<i></i>".repeat(6);
      preview.append(art, work);
      if (descriptions[key]) note.textContent = descriptions[key];
      button.replaceChildren(preview, make("span", "name", themes[i][1]), note);
    });
  }
  var paintedPet;
  function forgetPet() {
    // Text alone looks unchanged to put(), so clear the drawing by hand.
    var button = el("petChoice");
    button.textContent = button.textContent;
    paintedPet = null;
  }
  function renderPetChoice() {
    var button = el("petChoice");
    if (!button.querySelector("svg")) button.prepend(petArt());
    if (paintedPet !== state.pet) {
      paintedPet = state.pet;
      var preview = el("choices").querySelector(".pv-pet");
      if (preview) preview.replaceChildren(petArt());
    }
  }

  function mini(body) {
    var template = document.createElement("template");
    template.innerHTML =
      '<svg class="mini" aria-hidden="true" viewBox="0 0 92 52" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">' +
      body +
      "</svg>";
    return template.content.firstChild;
  }
  function miniDial(x, r) {
    return (
      '<circle cx="' +
      x +
      '" cy="26" r="' +
      r +
      '"/>' +
      '<path d="M' +
      x +
      " 26V" +
      (28 - r) +
      "M" +
      x +
      ' 26l8 5"/>'
    );
  }
  function miniTime(x, size) {
    return (
      '<text x="' +
      x +
      '" y="' +
      (26 + size * 0.35) +
      '" text-anchor="middle" font-size="' +
      size +
      '" font-weight="600" fill="currentColor" stroke="none">10:10</text>'
    );
  }
  function miniLayout(frame, art, lines) {
    return (
      '<rect rx="3" ' +
      frame +
      '/><rect stroke="none" fill="currentColor" opacity=".55" ' +
      art +
      '/><path stroke-width="1.5" d="' +
      lines +
      '"/>'
    );
  }
  var faceArt = [
      miniTime(46, 30),
      miniDial(46, 23),
      miniTime(24, 18) + miniDial(70, 19),
    ],
    layoutArt = [
      miniLayout(
        'x="29" y="2" width="34" height="48"',
        'x="30" y="3" width="32" height="18"',
        "M35 28h22M35 35h22M35 42h22",
      ),
      miniLayout(
        'x="10" y="4" width="72" height="44"',
        'x="11" y="5" width="28" height="42"',
        "M46 16h28M46 26h28M46 36h28",
      ),
      miniLayout(
        'x="10" y="4" width="72" height="44"',
        'x="53" y="5" width="28" height="42"',
        "M18 16h28M18 26h28M18 36h28",
      ),
    ],
    layoutNames = ["Portrait", "Clock left", "Clock right"];
  function decorateSettings() {
    if (!wide) return;
    Array.from(el("faceOptions").children).forEach(function (button, i) {
      if (faceArt[i]) button.prepend(mini(faceArt[i]));
    });
    Array.from(el("rotationOptions").children).forEach(function (button, i) {
      if (layoutArt[i])
        button.replaceChildren(mini(layoutArt[i]), layoutNames[i]);
    });
  }

  // Panels can render again after an action. Always return to their own opener.
  var openers = {
    watches: "faces",
    themes: "theme",
    review: "due",
    plan: "planning",
    week: "minutes",
    capturePanel: "capture",
    schedule: "agenda",
    links: "connect",
    peerPanel: "peerSync",
  };
  function panel(key) {
    if (!wide) return;
    var currentPanel = openers[key] ? key : null;
    el("panel").dataset.view = key;
    ["faces", "theme", "connect", "peerSync"].forEach(function (id) {
      if (currentPanel && openers[currentPanel] === id)
        el(id).setAttribute("aria-current", "page");
      else el(id).removeAttribute("aria-current");
    });
    if (key === "themes") {
      decorateThemes();
      renderPetChoice();
    }
    var heading = currentPanel && el(key).querySelector("h1");
    if (heading) {
      heading.tabIndex = -1;
      heading.focus({ preventScroll: true });
    }
  }
  function chart() {
    if (!wide) return;
    var values = Array.from(el("bars").children, function (row) { return state.history[row.deskDate]; });
    var max = Math.max.apply(null, values.concat(1));
    Array.from(el("bars").children).forEach(function (row, i) {
      var date = row.deskDate,
        weekday = "Sun Mon Tue Wed Thu Fri Sat".split(" ")[
          new Date(date + "T00:00:00Z").getUTCDay()
        ],
        line = make("span", "track"),
        bar = make("b");
      bar.style.width = (values[i] / max) * 100 + "%";
      line.append(bar);
      row.classList.toggle("today", date === day());
      row.replaceChildren(
        make("span", "", date === day() ? "Today" : weekday + " " + date.slice(8)),
        line,
        make("span", "amount", values[i] + " min"),
      );
    });
  }
  function events(ordered) {
    if (!wide) return;
    var rows = Array.from(el("events").children);
    rows.forEach(function (row, i) {
      var event = ordered[i],
        button = row.querySelector("button");
      if (!event || !button) return;
      button.setAttribute("aria-label", "Remove " + event.title);
      row.replaceChildren(
        make(
          "span",
          "when",
          event.time.slice(0, 10) + "\n" + timeText(event.time.slice(11)),
        ),
        make("span", "title", event.title),
        button,
      );
    });
  }

  function showSeconds() {
    var s = Math.max(0, secondsLeft());
    put("remaining", pad(Math.floor(s / 60)) + ":" + pad(s % 60));
  }

  function render() {
    // A blocked store can stop init before these fields exist.
    if (!Array.isArray(state.tasks) || !Array.isArray(state.done)) return;
    if (marksView && body.dataset.view !== view()) body.dataset.view = view();
    dress();
    report();
    if (!wide) return;
    if (state.theme === "pixel" || state.theme === "auto") paintScene();
    if (label.textContent !== el("phase").textContent)
      label.textContent = el("phase").textContent;
    // The shared page may have drawn its digits, so read the words themselves.
    var hour24 = now(),
      words = timeText(pad(hour24.getUTCHours()) + ":" + pad(hour24.getUTCMinutes())).split(" "),
      drawnAs = drawnDigits(),
      face = drawnAs + words.join(" ");
    if (clock.getAttribute("aria-label") !== words.join(" ") || clock.dataset.face !== face) {
      clock.dataset.face = face;
      clock.setAttribute("aria-label", words.join(" "));
      clock.setAttribute("role", "img");
      clock.replaceChildren(words[0], make("small", "", words[1] || ""));
      if (drawnAs) {
        var art = digitArt(words[0], drawnAs),
          box = make("span", "digitArt");
        box.style.width = (art.ratio * 0.8).toFixed(3) + "em";
        box.innerHTML = art.svg;
        clock.firstChild.replaceWith(box);
      }
    }
    var time = now(),
      hour = time.getUTCHours() + time.getUTCMinutes() / 60,
      part = hour < 10 ? 0 : hour < 18 ? 1 : 2;
    Array.from(track.children).forEach(function (item, i) {
      if (i < 3) item.classList.toggle("now", i === part);
      else item.style.left = (hour / 24) * 100 + "%";
    });
    renderPetChoice();
    el("sun").hidden =
      el("rise").textContent.indexOf("—") >= 0 ||
      !/[0-9]/.test(el("rise").textContent);
    Array.from(meter.children).forEach(function (bar, i) {
      bar.classList.toggle("filled", i < state.done.filter(Boolean).length);
    });
    Array.from(el("rows").children).forEach(function (row, i) {
      row.classList.toggle("empty", !state.tasks[i]);
    });
    var remote = body.hasAttribute("data-remote");
    if (!remote) showSeconds();
    el("start").classList.toggle("running", !!state.end);
  }
  var observers = [];
  function decorateButtons() {
    Object.keys(icons).forEach(function (id) {
      var b = el(id),
        template = document.createElement("template");
      template.innerHTML = icon(id);
      var svg = template.content.firstChild,
        raw = b.textContent;
      function decorate() {
        if (b.querySelector("svg")) return;
        var text = (raw = b.textContent);
        if (id === "minutes") text = text.replace(/^(\d+m) · Week$/, "My week · $1");
        if (id === "agenda") {
          b.title = text;
          if (text === "+ Add a calendar event") text = "Calendar";
        }
        if (id === "due")
          text = text.replace("Revise (", "Revision · ").replace(")", "");
        b.replaceChildren(svg, make("span", "", text));
      }
      decorate();
      var observer = new MutationObserver(decorate);
      observer.observe(b, { childList: true });
      observers.push(observer);
      journal.push(function () {
        // Read a label that changed after the last callback before restoring.
        if (!b.querySelector("svg")) raw = b.textContent;
        b.textContent = raw;
        b.removeAttribute("title");
      });
    });
  }

  // The reader sheet holds the files that the Kindle loads, passed through the same
  // rewrite as its engine. Sizes always resolve for a 600 by 800 screen. The
  // upright preview turns the device and leaves out the rotation of the page.
  var links = Array.from(document.querySelectorAll('link[rel="stylesheet"]')),
    wideSheet = el("wideSheet"),
    readerSheet = document.createElement("style"),
    source,
    dressed;
  readerSheet.id = "readerSheet";
  document.head.append(readerSheet);
  function sideways() {
    return state.rotation === "left" || state.rotation === "right";
  }
  function readerCss(turned) {
    if (source == null) {
      source = links
        .map(function (link) {
          var request = new XMLHttpRequest();
          request.open("GET", link.getAttribute("href"), false);
          request.send();
          if (request.status !== 200) throw new Error("Reader styles unavailable");
          return request.responseText;
        })
        .join("\n")
        // The old engine's rules apply, but this engine can still do more, such
        // as pick a picture file. So use a name that page code does not read.
        .replace(/\[data-legacy\]/g, "[data-reader]");
    }
    var css = window.deskLegacyCss(source, 600, 800);
    // Overlay bars match the reader, whatever the Mac scroll bar setting is.
    css += "\n::-webkit-scrollbar { width: 0; height: 0 }\n";
    if (!turned) return css;
    return (
      css.replace(/@media[^{]+/g, function (rule) {
        return rule.replace(/(width|height)/g, function (side) {
          return side === "width" ? "height" : "width";
        });
      }) +
      "#frame, #deskDecision, #editConflict { -webkit-transform: none !important }\n" +
      "#recovery { width: 800px; height: 600px }\n"
    );
  }
  function dress() {
    var turned = !wide && upright && sideways(),
      next = wide ? "wide" : turned ? "turned" : "reader";
    if (dressed === next) return;
    if (!wide) readerSheet.textContent = readerCss(turned);
    dressed = next;
    readerSheet.disabled = wide;
    // The wide sheet replaces desk.css. Other sheets follow the theme colors.
    links.forEach(function (link, i) {
      link.disabled = !wide || i === 0;
    });
    wideSheet.media = wide ? "all" : "not all";
    root.toggleAttribute("data-reader", !wide);
    // Shared code reads this to leave out reader-only drawing.
    body.toggleAttribute("data-native-mac", wide);
    body.dataset.layout = layout;
  }

  // Fill in data-view only when the shared page does not set it.
  var marksView = !body.hasAttribute("data-view");
  function view() {
    return state.view || "desk";
  }
  var told;
  function tell(chosen) {
    var handlers = window.webkit && window.webkit.messageHandlers;
    if (handlers && handlers.layout)
      handlers.layout.postMessage({
        layout: layout,
        rotation: state.rotation || "portrait",
        view: view(),
        chosen: chosen ? "yes" : "no",
      });
  }
  function report() {
    var next = [layout, upright, state.rotation, view()].join();
    if (next === told) return;
    told = next;
    tell(false);
  }
  // Keep the menu ticks current without waiting for the next clock refresh.
  el("watches").addEventListener("click", report);
  el("rotationOptions").addEventListener("click", function (event) {
    if (event.target.closest("button")) tell(true);
  });

  function refresh() {
    // Forms keep their nodes and text. Only the generated lists are redrawn.
    drawn = "";
    window.tick();
    if (el("home").hidden) {
      if (el("watches").style.display === "block") watchOptions();
      if (el("week").style.display === "block") week();
      if (el("schedule").style.display === "block") schedule();
      if (el("themes").style.display === "block") page("themes");
    }
  }
  function apply() {
    var focused = document.activeElement,
      frame = el("frame"),
      top = frame.scrollTop;
    if (wide !== (layout === "wide")) {
      arrangeTheme("");
      wide = !wide;
      if (wide) {
        arrange();
        decorateButtons();
      } else {
        observers.forEach(function (observer) {
          observer.disconnect();
        });
        observers = [];
        while (journal.length) journal.pop()();
        forgetPet();
        el("sun").hidden = false;
        el("start").classList.remove("running");
        Array.from(el("rows").children).forEach(function (row) {
          row.classList.remove("empty");
        });
        ["faces", "theme", "connect", "peerSync"].forEach(function (id) {
          el(id).removeAttribute("aria-current");
        });
      }
    }
    dress();
    refresh();
    frame.scrollTop = top;
    if (focused && focused !== body && frame.contains(focused))
      focused.focus({ preventScroll: true });
  }

  // The app's View menu. A preference here is the same field the reader edits.
  window.deskLook = {
    layout: function (next) {
      if (next !== "wide" && next !== "kindle") return false;
      layout = next;
      apply();
      return true;
    },
    upright: function (next) {
      upright = !!next;
      apply();
      return true;
    },
    choose: function (key, value) {
      if (key !== "view" && key !== "rotation") return false;
      if (
        el("frame").hidden ||
        window.readerDesk.closing ||
        !window.readerDesk.check()
      )
        return false;
      if (key === "view" && window.useView) {
        window.useView(value);
        window.tick();
        return true;
      }
      var usual = key === "view" ? "desk" : "portrait";
      if ((state[key] || usual) !== value) {
        state[key] = value;
        save();
      }
      window.tick();
      if (key === "view" && el("home").hidden) page("home");
      tell(key === "rotation");
      return true;
    },
  };
  // Keep presentation separate from shared state, actions and timers.
  window.desktopDesk = {
    panel: panel,
    chart: chart,
    events: events,
    render: render,
    settings: decorateSettings,
    opener: function (key) {
      var from = wide && openers[key] && el(openers[key]);
      // The calendar list has its own button when the row below leaves it out.
      if (key === "schedule" && from && getComputedStyle(from).display === "none") from = el("soon").querySelector("button:last-child");
      return from;
    },
  };
  setInterval(function () {
    if (window.readerDesk.closing || !state.end || body.hasAttribute("data-remote")) return;
    // Finish on time instead of waiting for the shared five-second refresh.
    if (secondsLeft() <= 0) window.tick();
    else if (wide) showSeconds();
  }, 1000);
  apply();
})();
