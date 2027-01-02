function el(k) {
  return document.getElementById(k);
}
function put(k, v) {
  var item = el(k);
  v = screenText(v);
  if (item.textContent === String(v)) return;
  if (k === "message" || k === "agenda") illustratedTap.keepHeight(item);
  item.textContent = v;
}
// What this screen can draw of someone's own words. Only for showing them.
function screenText(text) {
  return window.deskPlain ? window.deskPlain(text) : text;
}
function show(k, b) {
  if (k === "edit" && !b && document.body.getAttribute("data-writing") === "edit") leaveKeyboard();
  el(k).style.display = b ? "block" : "none";
}
function pad(n) {
  return (n < 10 ? "0" : "") + n;
}
var utcShift = (Number(document.body.getAttribute("data-offset")) || 0) * 1000;
function deskEpoch() {
  return Date.now() + (window.readerDesk ? clockDelta : 0);
}
function now() {
  return new Date(Date.now() + utcShift + clockDelta);
}
function day() {
  var today = now().toISOString().slice(0, 10);
  // A flight west, or a clock set back a little, can put today before the saved
  // day. The desk stays on its day until the clock gets there.
  return window.state && state.day && today < state.day && dayGap(today, state.day) === 1 ? state.day : today;
}
function dayGap(from, to) {
  return Math.round((Date.parse(to + "T00:00:00Z") - Date.parse(from + "T00:00:00Z")) / 86400000);
}
var state = {},
  editing,
  // Manifest v1. These decimal IDs match the first seven saved review keys.
  // Presentation order may change. Personal cards permanently own 7 onwards.
  deckV1 = [
    [0,
      "Probability",
      "If P(A) = 0.6 and P(B) = 0.5, what is the smallest possible P(A ∩ B)?",
      "0.1. Use P(A ∪ B) ≤ 1 in the inclusion–exclusion formula.",
    ],
    [1,
      "Linear algebra",
      "A 4 × 7 matrix has rank 3. What is the dimension of its null space?",
      "4. Rank plus nullity equals the number of columns.",
    ],
    [2,
      "Algorithms",
      "Why does breadth-first search find a shortest path in an unweighted graph?",
      "It visits vertices in order of increasing edge distance from the start.",
    ],
    [3,
      "Databases",
      "How does COUNT(x) differ from COUNT(*) in SQL?",
      "COUNT(x) skips NULL values in x. COUNT(*) counts every row.",
    ],
    [4,
      "Machine learning",
      "Why fit a scaler only on the training split?",
      "Using validation statistics leaks information about the held-out distribution.",
    ],
    [5,
      "Calculus",
      "Where does x³ − 3x have a local minimum?",
      "At x = 1. The derivative vanishes at ±1 and the second derivative is positive at 1.",
    ],
    [6,
      "AI",
      "What makes a heuristic admissible in A* search?",
      "It never overestimates the true minimum remaining cost.",
    ],
  ].map(function (row) {
    return {id: String(row[0]), subject: row[1], question: row[2], answer: row[3]};
  }),
  deck = deckV1.slice();
var themes = [
  [
    "quiet",
    "Japanese clock",
    "Large time display, quiet margins and simple controls.",
  ],
  [
    "press",
    "Vintage newspaper",
    "A daily masthead, serif type and double rules.",
  ],
  [
    "clean",
    "Productivity",
    "Time and daylight side by side, with a compact timer.",
  ],
  [
    "pixel",
    "Pixel companion",
    "Tap the companion to switch between seven animals.",
  ],
  [
    "auto",
    "Day cycle",
    "Morning brief before 10, focus first until 18, then evening review.",
  ],
  ["shelf", "Bookshelf", "Mark each book with a ribbon as you finish."],
  ["type", "Typewriter", "Type your list and use the round keys below."],
  ["blueprint", "Blueprint", "Your day as a measured drawing."],
  ["botanical", "Botanical", "Each finished priority opens a flower on the stem."],
  ["month", "Month poster", "The whole month beside your four priorities."],
];
try {
  state = window.readerDesk ? window.readerDesk.initial : JSON.parse(localStorage.desk || "{}");
} catch (e) {
  var blockedSave = true;
  put("storage", "Saved data unreadable. Using this session only.");
}
if (!state || typeof state !== "object" || Array.isArray(state)) {
  state = {};
  blockedSave = true;
  put("storage", "Saved data unreadable. Using this session only.");
}
function save(planStart) {
  if (blockedSave) return false;
  if (window.readerDesk) return window.readerDesk.save(state, planStart);
  try {
    localStorage.desk = JSON.stringify(state);
  } catch (e) {
    put("storage", "Storage unavailable. Changes last only for this session.");
    return false;
  }
}
// Today, Tomorrow or a short weekday with its date.
function dayWord(date) {
  var d = new Date(date + "T00:00:00Z");
  return date === day() ? "Today" : date === offset(1) ? "Tomorrow" :
    "Sun Mon Tue Wed Thu Fri Sat".split(" ")[d.getUTCDay()] + " " + d.getUTCDate();
}
function offset(n) {
  // The Kindle cannot read a bare date, so always name the time and UTC.
  return new Date(Date.parse(day() + "T00:00:00Z") + n * 86400000).toISOString().slice(0, 10);
}
// What cannot be undone takes a second tap on the same button. Any other tap,
// or six seconds, takes the question back.
var armed;
function disarm(e) {
  if (!armed || (e && (e.target === armed.button || armed.button.contains(e.target)))) return;
  clearTimeout(armed.timer);
  armed.button.textContent = armed.text;
  if (armed.label) armed.button.setAttribute("aria-label", armed.label);
  armed = null;
}
function twice(button, words, run) {
  if (armed && armed.button === button) {
    disarm();
    return run();
  }
  disarm();
  armed = {button: button, text: button.textContent, label: button.getAttribute("aria-label"), timer: setTimeout(disarm, 6000)};
  if (armed.label) button.setAttribute("aria-label", words + ". " + armed.label);
  button.textContent = words;
}
document.addEventListener("click", disarm, true);
function node(tag, parent, text) {
  var x = document.createElement(tag);
  x.textContent = screenText(text || "");
  el(parent).appendChild(x);
  return x;
}
// A landscape desk can share a physically upright keyboard. Keep the original
// inputs mounted so a rotation never copies, submits or discards the draft.
var keyboardBack;
function leaveKeyboard() {
  if (!keyboardBack || keyboardBack.hidden) return;
  var frame = el("frame");
  var focused = document.activeElement;
  if (focused && focused.form) focused.blur();
  document.body.removeAttribute("data-writing");
  keyboardBack.hidden = true;
  frame.scrollTop = 0;
  window.scrollTo(0, 0);
}
function setupKeyboard() {
  if (document.body.hasAttribute("data-native-mac")) return;
  var frame = el("frame");
  keyboardBack = document.createElement("button");
  keyboardBack.id = "keyboardBack";
  keyboardBack.type = "button";
  keyboardBack.hidden = true;
  keyboardBack.textContent = "Back to landscape";
  keyboardBack.onclick = function () {
    leaveKeyboard();
    var target = focusPanel ? el("focusSheet").querySelector("button") :
      el("home").hidden ? el("panel").querySelector("button") :
      el("edit").style.display === "block" ? el("edit").querySelector("button") : el("faces");
    target.focus();
  };
  frame.insertBefore(keyboardBack, frame.firstChild);
  function reveal() {
    var field = document.activeElement;
    if (keyboardBack.hidden || !field || !field.form) return;
    var rect = field.getBoundingClientRect();
    var top = keyboardBack.getBoundingClientRect().bottom + 8;
    var low = rect.bottom, bottom = window.innerHeight - 12;
    // Show the form's own button as well when both fit above the keyboard.
    var send = field.form.querySelector("button:not([type])");
    send = send && send.getBoundingClientRect();
    if (send && send.height && send.bottom - rect.top < bottom - top) low = Math.max(low, send.bottom);
    if (rect.top < top || rect.bottom > bottom) frame.scrollTop += rect.top - top;
    else if (low > bottom) frame.scrollTop += low - bottom;
  }
  document.addEventListener("focus", function (e) {
    var field = e.target;
    if (!field.form || !frame.contains(field) || !/^(INPUT|TEXTAREA)$/.test(field.tagName)) return;
    if (state.rotation !== "left" && state.rotation !== "right") return;
    document.body.setAttribute("data-writing", field.form.id);
    keyboardBack.hidden = false;
    requestAnimationFrame(reveal);
  }, true);
  window.addEventListener("resize", function () {
    if (!keyboardBack.hidden) requestAnimationFrame(reveal);
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && !keyboardBack.hidden) {
      e.preventDefault();
      keyboardBack.click();
    }
  });
}
setupKeyboard();

var panelTrigger;
function page(k) {
  if (k !== "home") interruptWelcome();
  if (k !== "home" && !el("home").hidden) panelTrigger = document.activeElement;
  if (window.desktopDesk && k !== "home") panelTrigger = window.desktopDesk.opener(k) || panelTrigger;
  leaveKeyboard();
  closeView();
  var opening = k === "home" && el("home").hidden;
  el("home").hidden = k !== "home";
  show("panel", k !== "home");
  if (opening) illustratedTap.opened();
  if (el("connectorPanel")) {
    if (k !== "connectorPanel" && el("connectorPanel").style.display === "block" && el("connectorPanel").leave) el("connectorPanel").leave();
    show("connectorPanel", k === "connectorPanel");
  }
  if (el("capturePanel")) show("capturePanel", k === "capturePanel");
  ["watches", "wallpapers", "quotes", "themes", "review", "plan", "week", "schedule", "links", "peerPanel"].forEach(
    function (p) {
      show(p, k === p);
    },
  );
  el("frame").scrollTop = 0;
  if (k === "watches") watchOptions();
  if (k === "themes") {
    el("choices").innerHTML = "";
    themes.forEach(function (t) {
      var b = node("button", "choices", t[1]);
      var s = document.createElement("small");
      s.textContent = t[2];
      b.appendChild(s);
      b.setAttribute("aria-pressed", "false");
      if (state.theme === t[0]) {
        b.className = "selected";
        b.setAttribute("aria-pressed", "true");
      }
      b.onclick = function () {
        state.theme = t[0];
        save();
        tick();
        page("home");
      };
    });
  }
  if (k === "home" && panelTrigger) {
    panelTrigger.focus();
    panelTrigger = null;
  }
  window.scrollTo(0, 0);
  if (window.desktopDesk) window.desktopDesk.panel(k);
}
function init() {
  // Apply the selected layout once, then respect future theme switches.
  if (!state.pixelDefaultApplied) {
    state.theme = "pixel";
    state.pixelDefaultApplied = true;
  }
  state.pet = state.pet || "cat";
  state.history = state.history || {};
  state.journal = state.journal || {};
  state.events = state.events || [];
  state.extra = state.extra || [];
  state.reviews = state.reviews || {};
  state.tasks = state.tasks || ["", "", "", ""];
  state.done = state.done || [];
  if (state.day !== day()) {
    if (state.day && state.day < offset(-1)) welcomeDue = true;
    show("edit", false);
    if (whenGiven) freshDate();
    turnDay(state, day());
  }
  state.duration =
    state.duration || (state.rest ? 5 : state.left > 1500 ? 50 : 25);
  if (state.left == null) state.left = 1500;
  save();
  rows();
}
var editingDay;
function openPriority(index, value) {
  interruptWelcome();
  editing = index;
  editingDay = state.day;
  el("task").value = value;
  el("task").placeholder = state.tasks[index] ? "Leave empty to remove" : "What do you want to finish?";
  show("edit", true);
  el("task").focus();
}
function hostedDraft(index, draft) {
  interruptWelcome();
  var dialog = document.createElement("section");
  var frame = el("frame");
  dialog.id = "earlierDraft";
  dialog.setAttribute("role", "dialog");
  dialog.setAttribute("aria-modal", "true");
  dialog.setAttribute("aria-label", "Earlier priority draft");
  frame.hidden = true;
  document.body.appendChild(dialog);
  node("h1", dialog.id, "Earlier priority draft");
  node("p", dialog.id, "From " + draft.day + "\n" + draft.value);
  node("p", dialog.id, "Today\n" + (state.tasks[index] || "Empty slot"));
  var target = state.day;
  ["Keep both", "Use draft today", "Discard old draft"].forEach(function (title, choice) {
    node("button", dialog.id, title).onclick = function () {
      document.body.removeChild(dialog);
      frame.hidden = false;
      illustratedTap.opened();
      if (choice === 1 && day() === target && state.day === target) {
        openPriority(index, draft.value);
        return;
      }
      if (choice === 2) {
        delete state.drafts["task" + index];
        save();
        rows();
      }
      el("rows").children[index].lastChild.focus();
    };
  });
  dialog.querySelector("button").focus();
}
if (!window.readerDesk) {
  el("task").oninput = function () {
    if (!state.drafts) state.drafts = {};
    state.drafts["task" + editing] = {day: editingDay, value: this.value};
    save();
  };
  el("edit").querySelector('[type="button"]').onclick = function () {
    if (state.drafts) delete state.drafts["task" + editing];
    show("edit", false);
    save();
    rows();
    focusRow(editing);
  };
}
// The form is gone. A keyboard or VoiceOver goes on from its priority.
function focusRow(i) {
  var row = el("rows").children[i];
  if (row) row.lastChild.focus();
}
// A corrected slip is still the same work: spaces, stops, or up to two letters
// in one longer word, or one missing in a short one. Another number, also a Roman
// one, is other work.
function sameWork(a, b) {
  function words(text) {
    return text.toLowerCase().replace(/(\d)[.,:\-](?=\d)/g, "$1#").replace(/[.,;:!?'"()\-]+/g, "").split(/\s+/).filter(Boolean);
  }
  a = words(a);
  b = words(b);
  if (a.join("") === b.join("")) return true;
  if (a.length !== b.length) return false;
  var changed = a.map(function (word, i) { return i; }).filter(function (i) { return a[i] !== b[i]; });
  if (changed.length !== 1) return false;
  a = a[changed[0]];
  b = b[changed[0]];
  if (/\d/.test(a + b) || (/^[ivx]+$/.test(a) && /^[ivx]+$/.test(b))) return false;
  var n = Math.min(a.length, b.length), start = 0, end = 0;
  while (start < n && a.charAt(start) === b.charAt(start)) start++;
  while (end < n - start && a.charAt(a.length - 1 - end) === b.charAt(b.length - 1 - end)) end++;
  var swapped = a.split("").sort().join("") === b.split("").sort().join("");
  a = a.slice(start, a.length - end);
  b = b.slice(start, b.length - end);
  return (n > 3 || swapped || (n > 1 && a.length + b.length < 2)) && a.length < 3 && b.length < 3;
}

function rows() {
  el("rows").innerHTML = "";
  // One long priority sets the size for all four, so they always match.
  var long = state.tasks.some(function (t) { return t && t.length > 42; });
  state.tasks.forEach(function (t, i) {
    var r = node("div", "rows"),
      m = document.createElement("button"),
      b = document.createElement("button");
    r.className = "row";
    if (long) r.setAttribute("data-long", "");
    m.className = "mark";
    m.textContent = state.done[i] ? "✓" : "□";
    m.setAttribute("aria-label", "Complete priority " + (i + 1));
    m.setAttribute("aria-pressed", !!state.done[i]);
    m.onclick = function () {
      state.done[i] = !state.done[i];
      save();
      rows();
      el("rows").querySelectorAll(".mark")[i].focus();
      tick();
    };
    var earlier = state.drafts && state.drafts["task" + i];
    // An inline background follows the words even when the theme changes.
    var label = state.done[i] ? b.appendChild(document.createElement("span")) : b;
    label.textContent = (earlier && earlier.day !== state.day ? "Draft · " : "") +
      (screenText(t) || "Add priority " + (i + 1));
    b.className = state.done[i] ? "done" : "";
    b.onclick = function () {
      if (state.day !== day()) { tick(); return; }
      var draft = state.drafts && state.drafts["task" + i];
      if (draft && draft.day !== state.day) {
        show("edit", false);
        if (window.readerDesk) return window.readerDesk.oldPriority(i, draft);
        return hostedDraft(i, draft);
      }
      openPriority(i, draft ? draft.value : t);
    };
    r.appendChild(m);
    r.appendChild(b);
  });
}
el("edit").onsubmit = function (e) {
  e.preventDefault();
  if (editingDay !== day() || state.day !== editingDay) {
    show("edit", false);
    tick();
    return;
  }
  // Saving nothing removes the priority.
  var t = el("task").value.trim(), old = state.tasks[editing] || "", step = state["step" + editing];
  if (state.drafts) delete state.drafts["task" + editing];
  if (t !== old) {
    var same = t && old && sameWork(old, t);
    if (same && step && step.task === old) state["step" + editing] = {task: t, text: step.text};
    if (!same) state.done[editing] = false;
    state.tasks[editing] = t;
  }
  show("edit", false);
  save();
  rows();
  focusRow(editing);
  tick();
};
// Another length ends the session on the clock, and its minutes are not counted.
function preset(button, n, rest) {
  if (!state.rest && state.left > 0 && (state.end || state.left < state.duration * 60) && !document.body.hasAttribute("data-remote"))
    return twice(button, "Tap again", function () { reset(n, rest); });
  disarm();
  reset(n, rest);
}
function reset(n, rest) {
  state.localSelected = true;
  state.end = 0;
  state.left = n * 60;
  state.duration = n;
  state.rest = !!rest;
  delete state.follow;
  delete state.keepGoing;
  save();
  tick();
}
function secondsLeft() {
  if (!state.end) return state.left;
  // A fresh helper epoch is rounded down to seconds. Never bank the fraction.
  return Math.min(state.left, Math.ceil((state.end - deskEpoch()) / 1000));
}
function toggle() {
  if (document.body.hasAttribute("data-remote")) {
    reset(25);
    return;
  }
  // A Pause tap may land between the deadline and the next display tick.
  var wasRunning = !!state.end;
  tick();
  if (wasRunning && !state.end) return;
  state.localSelected = true;
  if (state.end) {
    state.left = Math.max(1, secondsLeft());
    state.end = 0;
  } else {
    if (!state.left) reset(state.rest ? 25 : state.duration);
    state.end = deskEpoch() + state.left * 1000;
  }
  save();
  tick();
}
function due() {
  // The store only appends personal triples. Their IDs never depend on
  // the number or display order of built-in cards in this release.
  var cards = deck.concat(state.extra.map(function (row, ordinal) {
    return {id: String(7 + ordinal), subject: row[0], question: row[1], answer: row[2]};
  }));
  var stamp = deskEpoch();
  return cards.filter(function (card) {
    var prior = state.reviews[card.id];
    return !prior || prior.due <= stamp;
  });
}
function cyclePet() {
  var pets = petNames;
  state.pet = pets[(pets.indexOf(state.pet) + 1) % pets.length];
  save();
  tick();
}
function toggleRhythm() {
  state.fixed = !state.fixed;
  save();
  tick();
}
var drawn = "", drawnHorizon;
function tick() {
  if (window.readerDesk && (window.readerDesk.closing || !window.readerDesk.check())) return;
  if (day() !== state.day) {
    init();
    update();
  }
  var d = now(),
    h = d.getUTCHours(),
    hh = pad(h) + ":" + pad(d.getUTCMinutes()),
    phase = h < 10 ? "morning" : h < 18 ? "study" : "night";
  var cls = state.theme + (illustrated(state.theme) ? " drawn " : " ") + phase;
  if (document.body.className !== cls) document.body.className = cls;
  putTime("digits", timeText(hh).split(" ")[0]);
  put("meridiem", timeText(hh).split(" ")[1] || "");
  put(
    "date",
    "Sun Mon Tue Wed Thu Fri Sat".split(" ")[d.getUTCDay()] +
      " " +
      d.getUTCDate() +
      " " +
      "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split(" ")[
        d.getUTCMonth()
      ] +
      " " +
      d.getUTCFullYear(),
  );
  var s = secondsLeft();
  if (s <= 0 && state.end) {
    var endingShift = window.readerDesk ? window.readerDesk.shift(state.end) : utcShift + clockDelta;
    var key = new Date(state.end + endingShift)
      .toISOString()
      .slice(0, 10);
    // A block mirrored from Kitestring counts once Kitestring confirms it.
    if (state.follow) delete state.follow;
    else if (!state.rest) {
      if (state.duration === 5) state.keepGoing = true;
      state.history[key] = (state.history[key] || 0) + state.duration;
      if (key === day()) state.count++;
    }
    state.localSelected = false;
    state.end = state.left = s = 0;
    save();
  }
  if (typeof scheduleMirrorExpiry === "function") scheduleMirrorExpiry();
  var remote = readMirror();
  var mirror =
    remote &&
    !state.localSelected &&
    !state.end &&
    (!s || s === state.duration * 60);
  if (mirror) document.body.setAttribute("data-remote", "on");
  else if (document.body.hasAttribute("data-remote"))
    document.body.removeAttribute("data-remote");
  put(
    "remaining",
    mirror
      ? remote.minutes + " min"
      : s > 0
        ? Math.ceil(s / 60) + " min"
        : "Done",
  );
  put(
    "mode",
    mirror ? "Kitestring · " + remote.kind : state.rest ? "Break" : "Focus",
  );
  put(
    "start",
    state.end
      ? "Pause"
      : mirror
        ? "Local"
        : s
          ? "Start"
          : state.rest
            ? "Focus"
            : "Restart",
  );
  // Preset identity is independent of visual button order on Mac and reader.
  var presets = el("controls").querySelectorAll("[data-minutes]");
  for (var preset = 0; preset < presets.length; preset++) {
    var button = presets[preset];
    var length = Number(button.getAttribute("data-minutes"));
    var selected = String(!mirror && state.duration === length && !!state.rest === (length === 5));
    if (button.getAttribute("aria-pressed") !== selected)
      button.setAttribute("aria-pressed", selected);
  }
  var count = state.done.filter(Boolean).length,
    n = due().length;
  put("score", count + " / 4");
  var typed = state.theme === "type";
  put("due", typed ? "Revise" : "Revise (" + n + ")");
  put("minutes", typed ? "Week" : (state.history[day()] || 0) + "m · Week");
  var threshold = day() + "T" + hh;
  var event = state.events.reduce(function (next, item) {
    return item.time >= threshold && !deskLeaves("desk", item.title) && (!next || item.time < next.time) ? item : next;
  }, null);
  var agenda = window.readerDesk && window.readerDesk.agenda;
  if (agenda) event = agenda.next(event);
  var manualLabel = event
    ? (event.stale ? "Stale · " : "Next · ") +
      dayWord(event.time.slice(0, 10)) +
      (event.allDay ? "" : " " + timeText(event.time.slice(11))) +
      "  " +
      screenText(event.title)
    : "+ Add a calendar event";
  // The Pixel theme writes its own line below. Writing both every few seconds
  // made the reader's screen draw this strip twice each time.
  if (state.theme !== "pixel") put(
    "phase",
    h < 5 || h >= 22 ? "Quiet hours" : h < 10 ? "Good morning" : h < 18 ? "Study time" : "Evening review",
  );
  var nextTask = state.tasks.filter(function (t, i) {
    return t && !state.done[i];
  })[0];
  var msg =
    count === 4
      ? "All four done. Time to unwind."
      : state.end
        ? state.rest
          ? "Stretch a little."
          : "I’ll keep time."
        : nextTask ? (illustrated(state.theme) ? "Next up · " : "Next up — ") + screenText(nextTask) : "Add a priority to begin.";
  if (state.theme === "auto" && h >= 18)
    msg = state.tomorrow
      ? "Tomorrow’s plan is saved."
      : "What will you do differently tomorrow?";

  var period = state.theme === "pixel" && state.fixed
    ? "fixed"
    : h < 5 || h >= 22
      ? "night"
      : h < 10
        ? "morning"
        : h < 18
          ? "study"
          : "evening";
  if (document.body.getAttribute("data-period") !== period)
    document.body.setAttribute("data-period", period);
  put("petChoice", "Companion · " + state.pet);
  put("routine", "Daily changes · " + (state.fixed ? "off" : "on"));
  el("routine").setAttribute("aria-pressed", String(!state.fixed));
  showFeeds(event, remote, manualLabel);
  var mood = state.end
    ? state.rest
      ? "break"
      : "focus"
    : (mirror && remote.kind) ||
      (count === 4 ? "done" : period === "night" ? "night" : "idle");
  if (state.theme === "pixel") {
    put(
      "phase",
      {
        fixed: "My desk",
        morning: "Good morning",
        study: "Study time",
        evening: "Evening review",
        night: "Quiet hours",
      }[period],
    );
    if (!state.end && !mirror && count < 4) {
      if (period === "night" || period === "evening")
        msg = state.tomorrow
          ? "Tomorrow’s plan is saved."
          : "Reflect and plan tomorrow’s four.";
      if (period === "morning")
        msg = 4 - count + " priorities left · " + n + " cards due";
    }
    if (mirror)
      msg =
        "Kitestring · " + remote.minutes + "m " + remote.kind + " · read only";
  }
  put("planDate", planDay && planDay !== day()
    ? "Notes for " + planDay + " · Priorities for " + offset(1)
    : state.drafts && state.drafts.plan ? "Draft from " + planDay + " · Save to confirm" : "");
  put("planning", typed ? "Plan" : state.drafts && state.drafts.plan ? "Plan draft" : state.tomorrow ? "Plan saved" : "Reflect & plan");
  if (!state.end && !mirror && count < 4 && !nextTask && !state.tomorrow)
    msg = "Tap a row to add a priority.";
  paintFace(d, hh, msg, state.end || mirror ||
    (state.tomorrow && h >= 18 && msg === "Tomorrow’s plan is saved."));
  if (el("watches").style.display === "block") quotePreview();
  var horizon = document.body.hasAttribute("data-native-mac") ? "" : period;
  if (illustrated(state.theme) && !typed) {
    horizon = "";
    mood = state.end ? mood : "idle";
  }
  if (drawn !== state.pet + mood || horizon !== drawnHorizon) {
    drawnHorizon = horizon;
    drawn = state.pet + mood;
    el("pet").innerHTML = drawPet(state.pet, mood, horizon);
    el("pet").setAttribute(
      "aria-label",
      state.pet + " · " + mood + ". Tap to change companion",
    );
  }
  if (agenda) agenda.paint();
  if (window.desktopDesk) window.desktopDesk.render();
  renderView();
  focusPrompts();
}
var active;
function review() {
  page("review");
  var available = due();
  active = available[0];
  show("grade", false);
  show("reveal", active != null);
  var c = active;
  put("subject", c ? c.subject + " · " + available.length + " due" : "Up to date");
  put("question", c ? c.question : "No cards due right now.");
  put("answer", c ? "Try it on paper first." : "");
  var tools = el("cardTools"), sample = c && Number(c.id) < 7;
  tools.textContent = "";
  function tool(label, run) {
    var b = node("button", "cardTools", label);
    b.type = "button";
    b.onclick = function () { run(b); };
  }
  // A sync can move the cards while this page is open, so each tool asks which
  // card is on show when it is tapped.
  if (correcting) tool("Cancel correction", function () {
    if (state.drafts) delete state.drafts.card;
    correct(null);
    save();
    review();
  });
  else if (c && !sample) tool("Correct", function (b) {
    function start() { correct(active); review(); el("q").focus(); }
    if (el("q").value.trim() || el("a").value.trim()) twice(b, "Tap again to replace what you typed", start);
    else start();
  });
  if (c) tool("Remove card", function (b) { twice(b, "Tap again to remove", function () { retire([active.id]); }); });
  if (sample) tool("Hide the sample cards", function () { retire(sampleCards()); });
  if (!c && sampleCards().every(retired)) tool("Bring back the sample cards", function () {
    sampleCards().forEach(function (id) { state.reviews[id] = {days: 0, due: deskEpoch()}; });
    save();
    tick();
    review();
  });
}
// Cards are known by their place, so none can leave the list. A card that is
// due at the end of time never comes up again, on either device.
var cardOver = 253402300799999, correcting;
// The card being corrected is known by its words. Its place can change.
function correct(card) {
  correcting = card && {question: card.question, answer: card.answer};
  el("addTitle").textContent = card ? "Correct this card" : "Add a revision card";
  el("addcard").querySelector("button").textContent = card ? "Save correction" : "Add card";
  el("q").value = card ? card.question : "";
  el("a").value = card ? card.answer : "";
}
function retireOld() {
  var old = correcting, done = !old;
  state.extra.forEach(function (row, n) {
    var id = String(7 + n);
    if (done || row[1] !== old.question || row[2] !== old.answer || retired(id)) return;
    done = true;
    state.reviews[id] = {days: 90, due: cardOver};
  });
}
function retired(id) { return !!state.reviews[id] && state.reviews[id].due === cardOver; }
function sampleCards() { return deck.map(function (card) { return card.id; }); }
function retire(ids) {
  ids.forEach(function (id) { state.reviews[id] = {days: 90, due: cardOver}; });
  save();
  tick();
  review();
}
function reveal() {
  if (!active) return;
  put("answer", active.answer);
  show("reveal", false);
  show("grade", true);
  if (window.desktopDesk) el("answer").focus({preventScroll: true});
}
function grade(g) {
  if (!active) return;
  var days =
    g === 2 ? Math.min(90, ((state.reviews[active.id] || {}).days || 1) * 2) : g;
  state.reviews[active.id] = {
    days: days,
    due: deskEpoch() + (days ? days * 86400000 : 600000),
  };
  save();
  tick();
  review();
}
el("addcard").addEventListener("input", function () {
  if (!correcting || el("q").value || el("a").value) return;
  correct(null);
  review();
}, false);
el("addcard").onsubmit = function (e) {
  e.preventDefault();
  var q = el("q").value.replace(/^\s+|\s+$/g, ""),
    a = el("a").value.replace(/^\s+|\s+$/g, ""),
    hint = el("cardHint");
  hint.textContent = q && a ? "" : "Write a question and an answer.";
  hint.hidden = !hint.textContent;
  if (!q || !a) return;
  if (state.drafts) delete state.drafts.card;
  retireOld();
  state.extra.push(["My revision", q, a]);
  correct(null);
  save();
  tick();
  review();
};
var planDay, planDirty = false, planStart;
// Work ticked today is no suggestion for tomorrow.
function planTasks() {
  return state.tomorrow ? state.tomorrow.tasks : state.tasks.map(function (task, i) {
    return state.done[i] ? "" : task;
  });
}
el("journal").oninput = function (event) {
  planDirty = true;
  var i = Array.prototype.indexOf.call(el("next").children, event.target);
  // An edit made after a conflicting update is newer than that update.
  if (i >= 0) planStart.seen[i] = planTasks()[i];
};
function refreshPlan() {
  var note = el("notes"), text = state.journal[planDay] || "";
  if (note.value === planStart.text && text !== note.value) note.value = planStart.text = text;
  if (planDay !== day() || !planStart.tasks) return;
  planTasks().forEach(function (task, i) {
    var input = el("next").children[i];
    if (input.value === planStart.tasks[i] && planStart.seen[i] === planStart.tasks[i] && input.value !== task) {
      input.value = planStart.tasks[i] = planStart.seen[i] = task;
    }
  });
}
function plan() {
  page("plan");
  if (planDirty) return refreshPlan();
  var draft = state.drafts && state.drafts.plan;
  planDay = draft ? draft.day : day();
  // A legacy draft has no baseline. Every displayed slot may be intentional.
  var tasks = draft ? draft.wasTasks : planTasks();
  planStart = {day: planDay, text: draft ? draft.was || "" : state.journal[planDay] || "",
    tasks: tasks && tasks.slice(), seen: (draft && draft.seenTasks || tasks || planTasks()).slice()};
  put("planDate", "");
  planDirty = false;
  el("notes").value = draft ? draft.notes : state.journal[day()] || "";
  if (draft) put("planDate", "Draft from " + draft.day + " · Save to confirm");
  el("next").innerHTML = "";
  (draft ? draft.tasks : planTasks()).forEach(
    function (t, i) {
      var x = node("input", "next");
      x.value = t;
      x.placeholder = "Priority " + (i + 1);
      x.maxLength = 56;
      x.setAttribute("aria-label", "Tomorrow " + (i + 1));
    },
  );
  if (draft) refreshPlan();
  el("past").innerHTML = "";
  Object.keys(state.journal)
    .sort()
    .reverse()
    .forEach(function (k) {
      if (k !== day() && state.journal[k]) {
        node("h2", "past", k);
        node("p", "past", state.journal[k]);
      }
    });
  if (state.archived && window.readerDesk) oldYears();
}
// Years that left the desk are read one at a time.
function oldYears() {
  var list = node("div", "past");
  list.id = "oldYears";
  window.readerDesk.archive("", function (code, answer) {
    if (el("oldYears") !== list) return;
    if (code !== 200) return void node("p", "oldYears", "Older years could not be listed. Open this page again to retry.");
    answer.years.forEach(function (year) {
      var button = node("button", "oldYears", "Show " + year);
      button.type = "button";
      button.onclick = function () {
        button.disabled = true;
        window.readerDesk.archive(year, function (code, days) {
          if (el("oldYears") !== list) return;
          button.disabled = false;
          if (code !== 200) return void (button.textContent = year + " could not be read. Tap to retry");
          var shown = document.createElement("div"), minutes = 0;
          function add(tag, words) {
            var part = document.createElement(tag);
            part.textContent = words;
            shown.appendChild(part);
          }
          Object.keys(days.history).forEach(function (k) { minutes += days.history[k]; });
          add("h2", year + (minutes ? " · " + Math.floor(minutes / 60) + "h " + minutes % 60 + "m of focus" : ""));
          Object.keys(days.journal).sort().reverse().forEach(function (k) {
            if (!days.journal[k]) return;
            add("h2", k);
            add("p", days.journal[k]);
          });
          list.replaceChild(shown, button);
        });
      };
    });
  });
}
el("journal").onsubmit = function (e) {
  e.preventDefault();
  if (window.readerDesk && planDay !== day()) return window.readerDesk.oldPlan(commitPlan);
  commitPlan(true);
};
function commitPlan(includePriorities) {
  refreshPlan();
  planDirty = false;
  if (state.drafts) delete state.drafts.plan;
  state.journal[planDay] = el("notes").value;
  var tasks = Array.prototype.map.call(el("next").children, function (x) { return x.value; });
  // Four untouched suggestions are no plan. Unfinished work carries over anyway.
  if (includePriorities && (state.tomorrow || JSON.stringify(tasks) !== JSON.stringify(planTasks())))
    state.tomorrow = {date: offset(1), tasks: tasks};
  save(planStart);
  tick();
  page("home");
};
function week() {
  page("week");
  el("bars").innerHTML = "";
  var total = 0,
    max = 1,
    i;
  for (i = -6; i <= 0; i++) max = Math.max(max, state.history[offset(i)] || 0);
  for (i = -6; i <= 0; i++) {
    var k = offset(i),
      v = state.history[k] || 0;
    if (!v) continue;
    total += v;
    var line = node("div", "bars", k.slice(5)),
      bar = document.createElement("b");
    line.deskDate = k;
    bar.style.width = (v / max) * 46 + "%";
    line.appendChild(bar);
    line.appendChild(document.createTextNode(v + " min"));
  }
  put("weekTotal", total ? Math.floor(total / 60) + "h " + total % 60 + "m this week" : "Your focus time will appear here.");
  if (window.desktopDesk) window.desktopDesk.chart();
}
// Historical rows have no ID. Promote the whole original order once,
// atomically with the first calendar edit. Viewing does not migrate data.
function identifyEvents(events) {
  events.forEach(function (event, i) {
    if (!event.id) event.id = "legacy-" + i;
  });
}
function newEventID(list) {
  list = list || state.events;
  // Local record identifiers are not authorization tokens. Older browsers
  // may lack Web Crypto, so check the result against the current list too.
  var prefix = "", i;
  if (window.crypto && window.crypto.getRandomValues && window.Uint8Array) {
    var bytes = new Uint8Array(12);
    window.crypto.getRandomValues(bytes);
    for (i = 0; i < bytes.length; i++) prefix += ("0" + bytes[i].toString(16)).slice(-2);
  } else {
    for (i = 0; i < 24; i++) prefix += Math.floor(Math.random() * 16).toString(16);
  }
  var taken = {};
  list.forEach(function (event) { taken[event.id] = true; });
  for (i = 0; i <= list.length; i++) {
    var id = prefix + ("00000000" + i.toString(16)).slice(-8);
    if (!taken[id]) return id;
  }
}
// The date box holds a day the desk put there until the owner types another.
// An unfinished event used to keep yesterday's and was then added in the past.
var whenGiven, pastAsked;
function freshDate() {
  var box = el("when");
  if (!box.value || (box.value < day() && (whenGiven === undefined || box.value === whenGiven)))
    whenGiven = box.value = day();
  else if (whenGiven === undefined) whenGiven = "";
}
function schedule() {
  page("schedule");
  paintPicks();
  if (!el("when").value && state.drafts && state.drafts.event) {
    el("when").value = state.drafts.event.when;
    whenGiven = undefined;
  }
  freshDate();
  el("events").innerHTML = "";
  // Sort only the view. An imported list may be unsorted, and adding one
  // event must never rewrite the other entries or their identities.
  var ordered = state.events.slice().sort(function (a, b) {
    return a.time.localeCompare(b.time);
  });
  var today = day();
  var past = ordered.filter(function (v) { return v.time.slice(0, 10) < today; });
  ordered = ordered.filter(function (v) { return v.time.slice(0, 10) >= today; });
  var upcoming = ordered.length;
  if (showPast) ordered = ordered.concat(past.slice().reverse());
  ordered.forEach(function (v) {
    var r = node("p", "events");
    var b = document.createElement("button");
    b.textContent = "Remove";
    b.className = "right";
    b.onclick = function () {
      twice(b, "Tap again", function () {
        if (state.events.indexOf(v) === -1) return;
        identifyEvents(state.events);
        state.events = state.events.filter(function (event) { return event.id !== v.id; });
        save();
        tick();
        schedule();
      });
    };
    r.appendChild(b);
    r.appendChild(
      document.createTextNode(v.time.slice(0,10) + " " + timeText(v.time.slice(11)) + " · " + screenText(v.title)),
    );
  });
  if (window.readerDesk && window.readerDesk.agenda) window.readerDesk.agenda.open();
  // Calendars from the Mac may list events above, so say whose are missing.
  if (!upcoming && !(showPast && past.length))
    node("p", "events", past.length ? "Nothing of your own is coming up." : "You have not added any events.").className = "none";
  if (window.desktopDesk) window.desktopDesk.events(ordered);
  if (past.length) {
    var more = node("button", "events", showPast ? "Hide past events" : "Show " + past.length + (past.length > 1 ? " past events" : " past event"));
    more.type = "button";
    more.onclick = function () { showPast = !showPast; schedule(); };
  }
}
var showPast = false;
// Many copied events can push the form far below the screen.
function addEvent() {
  el("event").scrollIntoView();
  el("when").focus();
}
// The Kindle has no date or time picker, so both arrive as typed text.
// Read 8:30, 0830, 9.05, 7pm and 10:30 PM. Give back HH:MM or nothing.
function clockTyped(text) {
  var m = /^\s*(\d{1,2})\s*[:.]?\s*(\d{2})?\s*(?:([ap])\.?\s*m?\.?)?\s*$/i.exec(String(text || ""));
  if (!m) return "";
  var h = +m[1], min = +(m[2] || 0), half = (m[3] || "").toLowerCase();
  if (half) {
    if (h < 1 || h > 12) return "";
    h = (h % 12) + (half === "p" ? 12 : 0);
  }
  if (h > 23 || min > 59) return "";
  return pad(h) + ":" + pad(min);
}
function dayTyped(text) {
  var m = /^\s*(\d{4})-(\d{2})-(\d{2})\s*$/.exec(String(text || ""));
  if (!m) return "";
  var d = new Date(Date.UTC(+m[1], +m[2] - 1, +m[3]));
  if (+m[1] < 1970 || d.getUTCMonth() !== +m[2] - 1 || d.getUTCDate() !== +m[3]) return "";
  return m[1] + "-" + m[2] + "-" + m[3];
}
el("event").onsubmit = function (e) {
  e.preventDefault();
  var when = dayTyped(el("when").value),
    hour = clockTyped(el("hour").value),
    title = el("title").value.replace(/^\s+|\s+$/g, ""),
    hint = el("eventHint");
  // A time the desk cannot store used to be sent anyway. It was refused, and
  // every later edit queued behind it until the owner threw them all away.
  hint.textContent = !when
    ? "Write the date as year-month-day, such as " + day() + "."
    : !hour
      ? "Write the time like 09:30 or 2:15 pm."
      : !title
        ? "Give the event a title."
        : when + "T" + hour < now().toISOString().slice(0, 16) && pastAsked !== when + hour
          ? "That time is already past. Tap Add event again to keep it."
          : "";
  pastAsked = title ? when + hour : "";
  hint.hidden = !hint.textContent;
  if (hint.textContent) return;
  if (state.drafts) delete state.drafts.event;
  identifyEvents(state.events);
  state.events.push({
    id: newEventID(),
    time: when + "T" + hour,
    title: title,
  });
  save();
  this.reset();
  tick();
  page("home");
};
function load(path, ok, fail) {
  var x = new XMLHttpRequest();
  x.open("GET", "/" + path, true);
  x.timeout = 20000;
  x.onload = function () {
    if (x.status === 200) {
      try {
        ok(JSON.parse(x.responseText));
      } catch (e) {
        fail();
      }
    } else fail();
  };
  x.onerror = x.ontimeout = fail;
  x.send();
}
function validDaily(w) {
  return (
    w &&
    Array.isArray(w.time) &&
    w.time.length > 0 &&
    w.time.length <= 7 &&
    ["sunrise", "sunset"].every(function (k) {
      return (
        Array.isArray(w[k]) &&
        w[k].length === w.time.length &&
        w[k].every(function (t) {
          return typeof t === "string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d$/.test(t);
        })
      );
    })
  );
}
function daylight(w) {
  if (window.readerDesk && state.solar) return localDaylight();
  var i = validDaily(w) ? w.time.indexOf(day()) : -1;
  put("rise", "Sunrise " + (i < 0 ? "—" : timeText(w.sunrise[i].slice(-5))));
  put("set", "Sunset " + (i < 0 ? "—" : timeText(w.sunset[i].slice(-5))));
}
var airReading;
function renderAir() {
  put("air", airReading
    ? "US AQI " + airReading.us_aqi + " at " + timeText(airReading.time.slice(-5))
    : "AQI unavailable");
}
function update() {
  if (window.readerDesk && window.readerDesk.closing) return;
  daylight(state.sun);
  if (window.readerDesk) {
    put("weather", "Weather offline");
    put("air", "AQI offline");
    return;
  }
  load(
    "weather",
    function (w) {
      if (!validDaily(w.daily)) throw new Error("Invalid daylight times");
      state.sun = w.daily;
      save();
      daylight(w.daily);
      tick();
      put(
        "weather",
        Math.round(w.current.temperature_2m) +
          "°C · Rain chance " +
          w.daily.precipitation_probability_max[0] +
          "%",
      );
    },
    function () {
      put("weather", "Weather unavailable");
    },
  );
  load(
    "air",
    function (a) {
      airReading = a.current;
      renderAir();
    },
    function () {
      airReading = null;
      renderAir();
    },
  );
}
// Resolve the desk day before init can consume tomorrow's priorities.
var initialEpoch = Number(document.body.getAttribute("data-epoch"));
if (epochValid(initialEpoch) && initialEpoch > 0)
  clockDelta = initialEpoch * 1000 - Date.now();
// Only a fresh launcher session gets the reader preset.
if (/^\?panel=[a-f0-9]{32}$/.test(location.search) &&
    !state.face && !state.format && !state.quote && !state.rotation) {
  state.face = "both";
  state.format = "12";
  state.quote = "start";
  state.rotation = "portrait";
}
if (!window.readerDesk || window.readerDesk.check()) init();
if (!window.readerDesk) initDisplay();
setupViews();
tick();
update();
if (!window.readerDesk) initFeeds();
setInterval(tick, 5000);
setInterval(update, 1800000);
