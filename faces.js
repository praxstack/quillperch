function timeText(hm) {
  if (state.format !== "12") return hm;
  var h = Number(hm.slice(0, 2));
  return (h % 12 || 12) + hm.slice(2) + (h < 12 ? " AM" : " PM");
}
function quoteToday() {
  if (!state.quote || state.quote === "off") return "";
  if (state.quote === "pick") return quoteLine(findQuote(state.quotePick));
  var n = Math.floor(Date.parse(day() + "T00:00:00Z") / 86400000) + (state.quoteStep || 0);
  var group = state.quote;
  if (group === "mix") {
    group = ["start", "focus", "steady", "hard"][n % 4];
    n = Math.floor(n / 4);
  }
  var rows = quoteList(group);
  return rows.length ? quoteLine(rows[n % rows.length]) : "";
}
function nextQuote() {
  // One full round: four sets of 40, or every line of your own.
  var round = state.quote === "mine" && quoteList("mine").length || 160;
  state.quoteStep = ((state.quoteStep || 0) + 1) % round;
  save();
  tick();
  quotePreview();
}
function quotePreview() {
  put("sample", quoteToday() || "Show the usual desk message.");
  el("another").style.visibility = quoteToday() && state.quote !== "pick" ? "visible" : "hidden";
}
function watchOptions() {
  function group(id, property, list, picture) {
    var root = el(id);
    root.innerHTML = "";
    list.forEach(function (item) {
      var b = node("button", id, item[1]);
      var selected = (state[property] || list[0][0]) === item[0];
      if (picture) b.insertBefore(picture(item[0]), b.firstChild);
      if (selected) b.className = "selected";
      b.setAttribute("aria-pressed", String(selected));
      b.onclick = function () {
        state[property] = item[0];
        if (property === "quote") state.quoteStep = 0;
        save();
        daylight(state.sun);
        renderAir();
        tick();
        watchOptions();
        if (property === "quote" && !quoteToday() && (item[0] === "mine" || item[0] === "pick")) {
          // Nothing to show yet, so go where a line can be chosen or written.
          quoteLibrary(item[0] === "mine" ? "mine" : "start");
        } else if (property === "rotation") {
          page("home");
          el("faces").focus();
        } else {
          root.querySelector('[aria-pressed="true"]').focus();
        }
      };
    });
  }
  viewOptions();
  group("faceOptions", "face", [["digital","Digital"],["analogue","Analogue"],["both","Combined"]]);
  group("slotOptions", "slot", [["timer","Timer"],["calendar","Calendar"],["auto","Calendar, then timer"]]);
  group("dialOptions", "dial", [["classic","Classic"],["numbers","Numbers"],["roman","Roman"],["railway","Railway"],["dots","Dots"],["minimal","Minimal"],["night","Night"]], function (kind) {
    var box = document.createElement("span");
    box.className = "dialArt";
    box.innerHTML = makeDial(kind);
    turnDial(box, 10, 9);
    // One page may hold these names only once.
    for (var hands = box.querySelectorAll("[id]"), i = 0; i < hands.length; i++) hands[i].removeAttribute("id");
    return box;
  });
  group("digitsOptions", "digits", [["plain","Plain"],["flip","Flip"],["segment","Segment"],["pixel","Pixel"]], function (kind) {
    var box = document.createElement("span"), art = kind === "plain" ? null : digitArt("10:09", kind);
    box.className = "digitArt";
    if (art) box.innerHTML = art.svg; else box.textContent = "10:09";
    return box;
  });
  group("formatOptions", "format", [["24","24 h · 15:30"],["12","12 h · 3:30 PM"]]);
  group("rotationOptions","rotation",[["portrait","Portrait"],["left","↶ Left"],["right","↷ Right"]]);
  if (el("awakeOptions")) group("awakeOptions","awake",[["auto","Auto"],["always","Always"]]);
  group("quoteOptions","quote",[["off","Off"],["mix","Daily mix"],["start","Start small"],["focus","Focus"],["steady","Consistency"],["hard","Hard days"],["mine","Mine"],["pick","Pick one"]]);
  quotePreview();
  if (window.desktopDesk) window.desktopDesk.settings();
}
function classicDial() {
  var svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 120" width="100%" height="100%" aria-hidden="true"><circle cx="60" cy="60" r="58" fill="white" stroke="black" stroke-width="3"/>';
  for (var i = 0; i < 60; i++) {
    var major = i % 5 === 0;
    svg += '<path d="M60 5v' + (major ? 8 : 3) + '" stroke="black" stroke-width="' + (major ? 3 : 1.2) + '" transform="rotate(' + i*6 + ' 60 60)"/>';
  }
  return svg + '<g text-anchor="middle" font-family="Arial" font-size="15" font-weight="bold" fill="black"><text x="60" y="28">12</text><text x="98" y="65">3</text><text x="60" y="103">6</text><text x="22" y="65">9</text></g><g stroke="black" stroke-linecap="round"><path id="shortHand" d="M60 63V32" stroke-width="7"/><path id="longHand" d="M60 67V17" stroke-width="4"/></g><circle cx="60" cy="60" r="5"/><circle cx="60" cy="60" r="2" fill="white"/></svg>';
}
// Every dial shares one 120 unit square, so the desk and the full-screen clock
// draw the same design at any size.
function makeDial(kind) {
  if (!kind || kind === "classic") return classicDial();
  var ink = kind === "night" ? "white" : "black", paper = kind === "night" ? "black" : "white";
  var roman = "XII I II III IV V VI VII VIII IX X XI".split(" ");
  var out = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 120" width="100%" height="100%" aria-hidden="true">';
  out += '<circle cx="60" cy="60" r="58" fill="' + paper + '" stroke="' + (kind === "minimal" ? "none" : "black") +
    '" stroke-width="' + (kind === "railway" ? 4 : kind === "roman" ? 1.5 : 2.5) + '"/>';
  if (kind === "roman") out += '<circle cx="60" cy="60" r="54" fill="none" stroke="black" stroke-width="1"/>';
  function mark(i, top, length, width) {
    out += '<path d="M60 ' + top + "v" + length + '" stroke="' + ink + '" stroke-width="' + width + '" transform="rotate(' + i * 6 + ' 60 60)"/>';
  }
  for (var i = 0; i < 60; i++) {
    var hour = i % 5 === 0, quarter = i % 15 === 0, a = i * Math.PI / 30;
    if (kind === "railway") mark(i, 6, hour ? 13 : 4, hour ? 4.5 : 1.6);
    else if (kind === "night") { if (hour) mark(i, 7, quarter ? 14 : 9, quarter ? 4 : 2); }
    else if (kind === "minimal") { if (hour) mark(i, 4, quarter ? 12 : 5, quarter ? 3.5 : 2); }
    else if (kind === "dots") {
      if (hour) out += '<circle cx="' + (60 + 47 * Math.sin(a)).toFixed(1) + '" cy="' + (60 - 47 * Math.cos(a)).toFixed(1) + '" r="' + (quarter ? 4.5 : 2.2) + '"/>';
    } else if (kind === "numbers" && !hour) mark(i, 5, 3, 1);
    if (hour && (kind === "numbers" || kind === "roman")) {
      var far = kind === "roman" ? 43 : 45, big = kind === "roman" ? 11 : 14;
      out += '<text x="' + (60 + far * Math.sin(a)).toFixed(1) + '" y="' + (60 + big * 0.36 - far * Math.cos(a)).toFixed(1) +
        '" text-anchor="middle" font-size="' + big + '" font-weight="bold" font-family="' +
        (kind === "roman" ? "Palatino, Georgia, serif" : "Amazon Ember, Avenir Next, Arial, sans-serif") + '">' +
        (kind === "roman" ? roman[i / 5] : i / 5 || 12) + "</text>";
    }
  }
  var square = kind === "railway" || kind === "night", thin = kind === "minimal" || kind === "roman";
  return out + '<g stroke="' + ink + '" stroke-linecap="' + (square ? "butt" : "round") + '"><path id="shortHand" d="M60 ' + (square ? 70 : 60) + "V" + (thin ? 35 : 31) +
    '" stroke-width="' + (square ? 7.5 : thin ? 4 : 6) + '"/><path id="longHand" d="M60 ' + (square ? 72 : 60) + 'V15" stroke-width="' + (square ? 5 : thin ? 2.2 : 3.6) +
    '"/></g><circle cx="60" cy="60" r="' + (thin ? 3 : 4.5) + '" fill="' + ink + '"/></svg>';
}
function turnDial(root, h, m) {
  root.querySelector("#shortHand").setAttribute("transform", "rotate(" + ((h % 12) * 30 + m / 2) + " 60 60)");
  root.querySelector("#longHand").setAttribute("transform", "rotate(" + m * 6 + " 60 60)");
}
// Digits as drawings. Each digit is 60 wide and 100 high, a colon is 26 wide.
var DOTS = ["7555557", "2622227", "7117447", "7117117", "5557111", "7447117", "7447557", "7111222", "7557557", "7557117"];
var BARS = ["abcdef", "bc", "abged", "abgcd", "fgbc", "afgcd", "afgedc", "abc", "abcdefg", "abcdfg"];
function digitArt(text, kind) {
  var x = 0, out = "", bar = {a: "M14 6h32l-7 9H21z", d: "M14 94h32l-7-9H21z", g: "M13 50l6-5h22l6 5-6 5H19z",
    f: "M9 10l8 8v22l-7 7-3-3V13z", b: "M51 10l-8 8v22l7 7 3-3V13z", e: "M9 90l8-8V60l-7-7-3 3v31z", c: "M51 90l-8-8V60l7-7 3 3v31z"};
  // A flip clock keeps a card for each digit, so a single hour gets a zero.
  if (kind === "flip" && /^\d(:|$)/.test(text)) text = "0" + text;
  text.split("").forEach(function (c) {
    if (c === ":") {
      out += kind === "pixel" ? '<path d="M' + (x + 6) + ' 28h14v14h-14zM' + (x + 6) + ' 58h14v14h-14z"/>' :
        '<circle cx="' + (x + 13) + '" cy="34" r="6"/><circle cx="' + (x + 13) + '" cy="66" r="6"/>';
      x += 26;
      return;
    }
    var n = Number(c);
    if (kind === "flip") {
      out += '<rect x="' + (x + 2) + '" y="2" width="56" height="96" rx="9"/><text x="' + (x + 30) + '" y="74" fill="white" text-anchor="middle" font-size="68" font-weight="bold" font-family="Amazon Ember, Avenir Next, Arial, sans-serif">' + n +
        '</text><path d="M' + (x + 2) + ' 50h56" stroke="white" stroke-width="3"/>';
    } else if (kind === "segment") {
      out += '<g transform="translate(' + x + ' 0)">' + BARS[n].split("").map(function (s) { return '<path d="' + bar[s] + '"/>'; }).join("") + "</g>";
    } else {
      DOTS[n].split("").forEach(function (row, y) {
        for (var i = 0; i < 3; i++) if (row & (4 >> i)) out += '<path d="M' + (x + 5 + i * 17) + " " + (1 + y * 14) + 'h17v14h-17z"/>';
      });
    }
    x += 60;
  });
  return {ratio: x / 100, svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ' + x + ' 100" width="100%" height="100%" fill="currentColor"' +
    (kind === "pixel" ? ' shape-rendering="crispEdges"' : "") + ' aria-hidden="true">' + out + "</svg>"};
}
function drawnDigits() { return state.digits && state.digits !== "plain" ? state.digits : ""; }
// The words stay on the element for screen readers and for tests.
function putTime(id, text) {
  var item = el(id), kind = drawnDigits(), key = kind + text, parts = text.split(" ");
  if (!kind) {
    if (item.hasAttribute("data-time")) {
      item.removeAttribute("data-time");
      item.removeAttribute("aria-label");
      item.removeAttribute("role");
      item.textContent = "";
    }
    return put(id, text);
  }
  if (item.getAttribute("data-time") === key) return;
  item.setAttribute("data-time", key);
  item.setAttribute("role", "img");
  item.setAttribute("aria-label", text);
  var art = digitArt(parts[0], kind);
  item.innerHTML = '<span class="digitArt" style="width:' + (art.ratio * 0.8).toFixed(3) + 'em">' + art.svg + "</span>" + (parts[1] ? "<small>" + parts[1] + "</small>" : "");
}
// The space under the priorities shows the timer, the next events, or the
// events until a timer needs it.
// What the desk leaves out: short marks for calendars (c) and events (e). The
// calendar page still lists everything, and no name or title is stored.
function deskMark(kind, text) {
  var bytes = unescape(encodeURIComponent(String(text).replace(/[\uD800-\uDBFF][\uDC00-\uDFFF]|[\uD800-\uDFFF]/g, function (c) { return c.length === 2 ? c : "\uFFFD"; })));
  var h = 2166136261, i;
  for (i = 0; i < bytes.length; i++) {
    h ^= bytes.charCodeAt(i);
    h = (h + (h << 1) + (h << 4) + (h << 7) + (h << 8) + (h << 24)) >>> 0;
  }
  return kind + ("0000000" + h.toString(16)).slice(-8);
}
// One meeting can sit in several calendars. It leaves when it is hidden itself
// or when every calendar that holds it is hidden.
function deskLeaves(calendar, title, also) {
  if (!state.hide) return false;
  var list = " " + state.hide + " ", all = [calendar].concat(also || []);
  function has(mark) { return list.indexOf(" " + mark + " ") >= 0; }
  return calendarsHidden(calendar, also) || all.some(function (id) { return has(deskMark("e", id + "\n" + title)); });
}
function calendarsHidden(calendar, also) {
  var list = " " + (state.hide || "") + " ";
  return [calendar].concat(also || []).every(function (id) { return list.indexOf(" " + deskMark("c", id) + " ") >= 0; });
}
function switchMark(mark) {
  var list = (state.hide || "").split(" ").filter(Boolean), at = list.indexOf(mark);
  if (at >= 0) list.splice(at, 1);
  else {
    list.push(mark);
    // The oldest event gives way first, then the oldest calendar.
    while (list.length > 80) {
      for (at = 0; at < list.length - 1 && list[at].charAt(0) !== "e";) at++;
      list.splice(at < list.length - 1 ? at : 0, 1);
    }
  }
  state.hide = list.join(" ");
  save();
  tick();
}
var pickingDesk = false;
function paintPicks() {
  var box = el("deskPick"), open = pickingDesk;
  box.hidden = !open;
  if (!open) {
    // Nothing from a shared calendar stays behind in a closed list.
    box.innerHTML = "";
    box.removeAttribute("data-key");
    return;
  }
  var agenda = window.readerDesk && window.readerDesk.agenda, seen = {}, count = 0;
  var stamp = day() + "T" + pad(now().getUTCHours()) + ":" + pad(now().getUTCMinutes());
  var lines = [], held = document.activeElement && box.contains(document.activeElement) ? document.activeElement.getAttribute("data-mark") : "";
  function line() { lines.push([].slice.call(arguments)); }
  function draw(mark, name, note, off) {
    if (!name) { addNode(box, "h2", "", mark); return; }
    var row = addNode(box, "p"), on = (" " + (state.hide || "") + " ").indexOf(" " + mark + " ") < 0, button = addNode(row, "button", "right", off ? "Calendar hidden" : on ? "Shown" : "Hidden");
    button.type = "button";
    button.disabled = !!off;
    button.setAttribute("data-mark", mark);
    button.setAttribute("aria-label", "Show " + screenText(name) + " on the desk");
    button.setAttribute("aria-pressed", String(on && !off));
    button.onclick = function () {
      switchMark(mark);
      paintPicks();
    };
    row.appendChild(document.createTextNode(screenText(name)));
    if (note) addNode(row, "small", "", screenText(note));
  }
  line("Calendars");
  line(deskMark("c", "desk"), "Added on this desk", "");
  (agenda ? agenda.calendars() : []).forEach(function (c) { line(deskMark("c", c.id), c.name, c.account); });
  var list = agenda ? agenda.upcoming(true) : [];
  state.events.forEach(function (event) {
    if (event.time >= stamp) list.push({day: event.time.slice(0, 10), order: event.time.slice(11), title: event.title, id: "desk", calendar: "Added on this desk"});
  });
  list.sort(function (a, b) { return a.day + a.order < b.day + b.order ? -1 : 1; });
  if (list.length) line("Coming up");
  list.forEach(function (row) {
    var mark = deskMark("e", row.id + "\n" + row.title);
    if (seen[mark] || count >= 20) return;
    seen[mark] = true;
    count++;
    line(mark, row.title, row.calendar, calendarsHidden(row.id, row.also));
  });
  // The other device may change a choice while this list is open.
  var key = JSON.stringify([state.hide || "", lines]);
  if (box.getAttribute("data-key") === key) return;
  box.setAttribute("data-key", key);
  box.innerHTML = "";
  lines.forEach(function (row) { draw.apply(null, row); });
  var again = held && box.querySelector('[data-mark="' + held + '"]');
  if (again) again.focus();
}
function pickDesk() {
  var button = el("pickDesk"), open = pickingDesk = !pickingDesk;
  button.setAttribute("aria-expanded", String(open));
  button.textContent = open ? "Done choosing" : "Choose what shows on the desk";
  paintPicks();
}
function paintSlot() {
  if (pickingDesk) paintPicks();
  var mode = state.slot || "timer", body = document.body, used = state.end || state.left && state.left !== state.duration * 60 || body.hasAttribute("data-remote");
  var show = (mode === "calendar" || mode === "auto" && !used) && !illustrated(state.theme);
  if (body.getAttribute("data-slot") !== (show ? "calendar" : "timer")) body.setAttribute("data-slot", show ? "calendar" : "timer");
  if (!show) return;
  put("soonStart", state.end ? Math.max(1, Math.ceil(secondsLeft() / 60)) + " min · Pause" : used ? el("start").textContent : (state.rest && state.left ? "Break " : "Focus ") + (state.rest && !state.left ? 25 : state.duration) + " min");
  var agenda = window.readerDesk && window.readerDesk.agenda, stamp = day() + "T" + pad(now().getUTCHours()) + ":" + pad(now().getUTCMinutes());
  var list = agenda ? agenda.upcoming() : [];
  state.events.forEach(function (event) {
    if (event.time >= stamp && !deskLeaves("desk", event.title)) list.push({day: event.time.slice(0, 10), order: event.time.slice(11), when: timeText(event.time.slice(11)), title: event.title});
  });
  list.sort(function (a, b) {
    var x = a.day + a.order + "\n" + a.title, y = b.day + b.order + "\n" + b.title;
    return x < y ? -1 : x > y ? 1 : 0;
  });
  // Old calendar copies say so, in place of the third event.
  var old = agenda && agenda.old();
  list = list.slice(0, old ? 2 : 3).map(function (row) {
    return [dayWord(row.day), row.when, screenText(row.title)];
  });
  var key = JSON.stringify([list, old]), box = el("soonList");
  if (box.getAttribute("data-key") === key) return;
  box.setAttribute("data-key", key);
  box.innerHTML = "";
  list.forEach(function (row, i) {
    var line = addNode(box, "p", old && i ? "soonExtra" : "");
    addNode(line, "b", "", row[0]);
    addNode(line, "span", row[1].length > 8 ? "soonWhen soonLong" : "soonWhen", row[1]);
    addNode(line, "span", "", row[2]);
  });
  if (old) addNode(box, "p", "soonNote", old);
  if (!list.length && !old) addNode(box, "p", "", "Nothing coming up. Add an event to see it here.");
}
// These looks draw the desk as one object and share a layout.
function illustrated(theme) {
  return ["shelf", "type", "blueprint", "botanical", "month"].indexOf(theme) >= 0;
}
// Use the actual controls. Undo each move before changing the Mac layout,
// which has its own list of places to put things back.
var arrangeTheme = (function () {
  var current = "", undo = [];
  function move(item, parent, before) {
    var home = item.parentNode, next = item.nextSibling;
    parent.insertBefore(item, before || null);
    undo.push(function () { home.insertBefore(item, next); });
  }
  return function (theme) {
    var look = illustrated(theme) ? theme : "";
    if (look === current) return;
    while (undo.length) undo.pop()();
    current = look;
    var home = el("home"), keys = home.querySelector("nav");
    home.className = look ? "illustrated" : "";
    if (!look) return;
    move(el("clock"), el("timeCard"));
    move(el("date"), el("timeCard"));
    move(el("message"), el("priorities"), el("edit"));
    move(el("focusAction"), el("controls"));
    if (el("agenda").parentNode === keys) move(el("agenda"), home);
    if (look !== "type") {
      move(el("counter"), el("hero"));
    } else {
      move(el("start"), keys, el("due"));
      move(el("faces"), keys);
      move(el("theme"), keys);
    }
  };
}());

// Botanical shows a pressed fern and Month poster a calendar. Blueprint draws
// its measure in the style sheet alone.
function fern() {
  var out = '<path d="M50 118C47 84 49 44 60 6"/>', i, y, x, long;
  for (i = 0; i < 11; i++) {
    y = 104 - i * 9;
    x = 48.5 + i * i * 0.085;
    long = 38 - Math.abs(i - 2) * 3.4;
    [-1, 1].forEach(function (side) {
      var tip = x + side * long, up = y - 13 - i / 2;
      out += '<path fill="' + (side < 0 ? "white" : "#bbb") + '" d="M' + x + " " + y + "Q" + (x + side * long * 0.45) + " " + (up - 5) + " " + tip + " " + up +
        "Q" + (x + side * long * 0.6) + " " + (y + 1) + " " + x + " " + y + 'z"/>';
    });
  }
  return '<svg viewBox="6 -14 90 134"><g fill="none" stroke="#333" stroke-width="1.5">' + out + "</g></svg>";
}
function monthTable(date) {
  var year = date.getUTCFullYear(), month = date.getUTCMonth(), today = date.getUTCDate();
  var skip = (new Date(Date.UTC(year, month, 1)).getUTCDay() + 6) % 7;
  var last = new Date(Date.UTC(year, month + 1, 0)).getUTCDate(), out = "", start, i, n;
  for (start = 1 - skip; start <= last; start += 7) {
    out += today >= start && today < start + 7 ? '<tr class="week">' : "<tr>";
    for (i = 0; i < 7; i++) {
      n = start + i;
      out += '<td class="' + (n === today ? "today" : n < today ? "past" : "") + '">' + (n > 0 && n <= last ? n : "") + "</td>";
    }
    out += "</tr>";
  }
  return "<table><caption>" + "January February March April May June July August September October November December".split(" ")[month] +
    '</caption><tr class="week"><th>M</th><th>T</th><th>W</th><th>T</th><th>F</th><th>S</th><th>S</th></tr>' + out + "</table>";
}
function paintArt(date) {
  var box = el("lookArt"), theme = state.theme, key = theme === "month" ? date.toISOString().slice(0, 10) : theme === "botanical" ? theme : "";
  if (box.getAttribute("data-key") === key) return;
  box.setAttribute("data-key", key);
  box.innerHTML = theme === "month" ? monthTable(date) : key ? fern() : "";
}

// Old WebKit can send a mouse sequence and click 300 ms after touchend.
// Keep the two deadlines separate so a mouseup cannot release a later touch.
var illustratedTap = (function () {
  var touch, mouse, wanted, pinned = [], settled;
  function set(room) {
    if (document.body.getAttribute("data-room") !== room) document.body.setAttribute("data-room", room);
  }
  // The free height of the page. A notice that stays at the foot covers part of it.
  function space() {
    var turned = state.rotation === "left" || state.rotation === "right";
    // The Mac's Kindle layout is always one 600 by 800 sheet. Its window turns later.
    var sheet = document.body.getAttribute("data-layout") === "kindle";
    var notice = turned && !sheet ? null : el("deskNotice");
    return (sheet ? (turned ? 600 : 800) : turned ? innerWidth : innerHeight) -
      (notice ? notice.offsetHeight : 0);
  }
  // Roomy rows stay while the page fits the screen. Words differ in width, so
  // measure them, and decide again only when something here has changed.
  function fit() {
    var home = el("home");
    if (!wanted || !illustrated(state.theme)) return;
    if (wanted === "no") return set(wanted);
    // The editor takes space for a moment. A closed desk has no height.
    if (el("edit").offsetHeight || !home.offsetHeight || document.body.getAttribute("data-layout") === "wide") return;
    var end = space(), scene = [state.theme, state.rotation, innerWidth, innerHeight, end,
      el("rows").textContent, el("message").textContent, el("agenda").textContent].join("\n");
    // A warning about saving stands under the last button.
    function foot() {
      var last = el("storage").offsetHeight ? el("storage") : home;
      return last.offsetTop + last.offsetHeight;
    }
    function seen() { return [document.body.getAttribute("data-room"), foot(), scene].join("\n"); }
    if (settled === seen()) return;
    set("yes");
    var tall = foot();
    if (tall > end) {
      set("no");
      // A short window has no roomy rows to give up.
      if (foot() >= tall) set("yes");
    }
    settled = seen();
  }
  function apply() {
    if (touch || mouse) return;
    while (pinned.length) {
      var item = pinned.pop();
      item.style.height = item.style.overflow = "";
    }
    fit();
  }
  function endTouch() { touch = null; apply(); }
  function endMouse() { mouse = null; apply(); }
  function finger(e) {
    if (!touch && !illustrated(state.theme)) return;
    clearTimeout(touch);
    if (e.touches.length) touch = setTimeout(endTouch, 10000);
    else if (e.type === "touchcancel") endTouch();
    else touch = setTimeout(endTouch, 400);
  }
  document.addEventListener("touchstart", finger, true);
  document.addEventListener("touchend", finger, true);
  document.addEventListener("touchcancel", finger, true);
  document.addEventListener("mousedown", function () {
    if (!illustrated(state.theme)) return;
    clearTimeout(mouse);
    mouse = setTimeout(endMouse, 10000);
  }, true);
  document.addEventListener("mouseup", function () {
    if (!mouse) return;
    clearTimeout(mouse);
    mouse = setTimeout(endMouse, 0);
  }, true);
  return {
    room: function (room) {
      wanted = room ? "yes" : "no";
      apply();
    },
    // For a desk that just came into view. No tap can be waiting for its buttons.
    opened: fit,
    // Only measure a line when its words actually change during a press.
    keepHeight: function (item) {
      if ((!touch && !mouse) || !illustrated(state.theme) || item.style.height) return;
      var height = item.offsetHeight;
      if (!height) return;
      item.style.height = height + "px";
      item.style.overflow = "hidden";
      pinned.push(item);
    }
  };
}());

function paintFace(date, hm, msg, important) {
  arrangeTheme(state.theme);
  paintSlot();
  var face = state.face || "digital", quote = important ? "" : quoteToday(), body = document.body;
  function attr(key, value) {
    if (body.getAttribute(key) !== value) body.setAttribute(key, value);
  }
  attr("data-face",face);
  attr("data-daylight", /[0-9]/.test(el("rise").textContent) ? "yes" : "no");
  attr("data-rotation",state.rotation || "portrait");
  attr("data-quote",quote ? "on" : "off");
  put("message", quote || msg);
  // Longer lines wrap in smaller type. The view shows them in full.
  var size = quote.length > 90 ? "small" : quote.length > 44 ? "long" : "";
  attr("data-length", size);
  paintArt(date);
  if (illustrated(state.theme)) {
    illustratedTap.room(size !== "small");
    return;
  }
  if (face === "digital") return;
  var dial = el("dial"), design = state.dial || "classic";
  if (dial.getAttribute("data-dial") !== design) {
    dial.innerHTML = makeDial(design);
    dial.setAttribute("data-dial", design);
    dial.removeAttribute("aria-label");
  }
  if (el("dial").getAttribute("aria-label") !== timeText(hm)) {
    turnDial(dial, date.getUTCHours(), date.getUTCMinutes());
    el("dial").setAttribute("aria-label",timeText(hm));
  }
  put("watchPhase",el("phase").textContent);
  if (face === "both") putTime("watchTime", timeText(hm));
  else {
    if (el("watchTime").hasAttribute("data-time")) { el("watchTime").removeAttribute("data-time"); el("watchTime").removeAttribute("aria-label"); el("watchTime").removeAttribute("role"); el("watchTime").textContent = ""; }
    put("watchTime", state.format === "12" ? timeText(hm).slice(-2) : "");
  }
  put("watchSun",el("rise").textContent + "\n" + el("set").textContent);
}
