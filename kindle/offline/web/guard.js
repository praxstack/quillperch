// Keep irreversible date changes separate from display refreshes.
function deskGuard(bridge, exit) {
  "use strict";
  var anchorWall = Date.now(), anchorMono = performance.now(), blocked = false;
  var trusted, prompt, initialized = false, localZone;
  var frame = document.getElementById("frame");
  function wall() { return Date.now() + clockDelta; }
  function shift(at) {
    return localZone ? -new Date(at).getTimezoneOffset() * 60000 : utcShift;
  }
  function dismiss() {
    if (!prompt) return;
    prompt.parentNode.removeChild(prompt);
    prompt = null;
    frame.hidden = false;
    illustratedTap.opened();
  }
  function ask(title, detail, options) {
    interruptWelcome();
    dismiss();
    frame.hidden = true;
    prompt = document.createElement("section");
    prompt.id = "deskDecision";
    prompt.setAttribute("role", "dialog");
    prompt.setAttribute("aria-modal", "true");
    prompt.setAttribute("aria-label", title);
    var heading = document.createElement("h1"), message = document.createElement("p");
    heading.textContent = title;
    message.textContent = screenText(detail);
    prompt.appendChild(heading);
    prompt.appendChild(message);
    options.forEach(function (choice) {
      var button = document.createElement("button");
      button.textContent = choice[0];
      button.onclick = function () { dismiss(); choice[1](); };
      prompt.appendChild(button);
    });
    document.body.appendChild(prompt);
    prompt.querySelector("button").focus();
  }
  function dateAt(ms) {
    return new Date(ms + shift(ms)).toISOString().slice(0, 10);
  }
  // The helper's uptime includes suspend. Project the original wall clock
  // from that independent clock instead of trusting a jump on wake.
  var firstUp, firstWall, checking, rejected;
  bridge.sample = function (up) {
    if (!up) return;
    if (!firstUp) { firstUp = up; firstWall = Date.now(); }
    anchorWall = firstWall + up - firstUp;
    anchorMono = performance.now();
  };
  // Days between the saved day and the clock.
  function away() { return Math.round((Date.parse(dateAt(wall()) + "T00:00:00Z") - Date.parse(state.day + "T00:00:00Z")) / 86400000); }
  // A flight west moves the date and not the clock. A clock that went back is wrong.
  function early() {
    var gap = away();
    return gap < -1 || (gap < 0 && !!state.lastTrustedMs && wall() < state.lastTrustedMs - 60000);
  }
  function suspect(resting) {
    var stamp = wall(), today = dateAt(stamp);
    var drift = (Date.now() - anchorWall) - (performance.now() - anchorMono);
    return Math.abs(drift) > 60000 ||
      (Math.abs(drift) > 2000 && today !== dateAt(stamp - drift)) || early() ||
      (state.lastTrustedMs && stamp < state.lastTrustedMs - 60000) ||
      (!resting && !initialized && away() > 1) ||
      (state.end && state.end - stamp > state.duration * 60000 + 60000);
  }
  function resolve(accept) {
    if (early() || (!accept && suspect())) {
      explain();
      return;
    }
    blocked = false;
    firstUp = rejected = null;
    anchorWall = Date.now();
    anchorMono = performance.now();
    trusted = wall();
    initialized = true;
    delete state.clockHold;
    state.lastTrustedMs = trusted;
    init();
    update();
    tick();
    illustratedTap.opened();
  }
  // A weekend away is no fault of the clock, so nothing is paused or held.
  function greet() {
    var today = dateAt(wall());
    ask("Welcome back", "The desk was last open on " + state.day + ". Your device says today is " + today + ", " +
      timeText(new Date(wall() + shift(wall())).toISOString().slice(11,16)) + ".\nUnfinished priorities come along.", [
      ["Yes, start today", function () { if (dateAt(wall()) !== today) greet(); else resolve(true); }],
      ["Exit desk", exit]
    ]);
  }
  function explain() {
    var today = dateAt(wall());
    var actions = [["Recheck", function () { resolve(false); }]];
    if (!early()) {
      actions.push(["Use displayed date", function () {
        if (dateAt(wall()) !== today) { explain(); return; }
        resolve(true);
      }]);
    }
    actions.push(["Exit desk", exit]);
    var hm = new Date(wall() + shift(wall())).toISOString().slice(11,16);
    ask("Check clock", "Saved day " + state.day + " · Device " + today + " " + timeText(hm) +
      "\nNo timer credit was added. Check your device clock, then recheck." +
      (early() ? "\nThe device date is earlier than the saved desk. If the saved date was wrong, back up and restore a corrected copy from the File menu on Mac." :
       "\nAccepting this date applies any due plan. A paused timer stays paused."), actions);
  }
  function check() {
    if (blocked || checking) return false;
    if (localZone === undefined) localZone = utcShift === -new Date(wall()).getTimezoneOffset() * 60000;
    // A tick or tap can beat both the first heartbeat and the wake event.
    var drift = Date.now() - anchorWall - (performance.now() - anchorMono);
    if (initialized && !rejected && bridge.resample &&
        (window.deskClockGap || (Math.abs(drift) > 2000 && suspect()))) {
      var requested = Date.now();
      checking = true;
      bridge.resample(function (info) {
        checking = false;
        // The sampling request itself can span another sleep.
        if (!info || Math.abs(Date.now() - requested) > 2000) return;
        window.deskClockGap = false;
        rejected = !info.trusted;
        if (firstUp && info.uptime) bridge.sample(info.uptime);
        else {
          anchorWall = info.epoch - clockDelta;
          anchorMono = performance.now();
        }
        // The browser clock can also have changed independently.
        if (suspect()) rejected = true;
        tick();
      });
      return false;
    }
    if (state.clockHold || rejected || suspect()) {
      blocked = true;
      if (!state.clockHold && !rejected && !suspect(true)) { greet(); return false; }
      if (state.end) {
        var reference = trusted || state.lastTrustedMs;
        if (reference) state.left = Math.max(1, Math.min(state.left,
          Math.ceil((state.end - reference) / 1000)));
        state.localSelected = true;
        state.end = 0;
      }
      state.clockHold = true;
      save();
      explain();
      return false;
    }
    trusted = wall();
    utcShift = shift(trusted);
    initialized = true;
    return true;
  }
  bridge.check = check;
  bridge.blocked = function () { return blocked; };
  bridge.trusted = function () { return blocked ? null : trusted; };
  bridge.shift = shift;
  bridge.hasPrompt = function () { return !!prompt; };
  bridge.oldPriority = function (index, draft) {
    var target = state.day;
    ask("Earlier priority draft", "From " + draft.day + "\n" + draft.value +
      "\n\nToday\n" + (state.tasks[index] || "Empty slot"), [
      ["Keep both", function () {}],
      ["Use draft today", function () {
        if (!check() || state.day !== target || day() !== target) return;
        openPriority(index, draft.value);
      }],
      ["Discard old draft", function () {
        delete state.drafts["task" + index];
        save();
        rows();
      }]
    ]);
  };
  bridge.oldPlan = function (commit) {
    var target = day();
    ask("Earlier reflection", "Keep the note on " + planDay +
      ". Apply these four priorities to " + offset(1) + "?", [
      ["Keep draft", function () {}],
      ["Save note only", function () {
        if (check() && day() === target) commit(false);
      }],
      ["Use for tomorrow", function () {
        if (check() && day() === target) commit(true);
      }]
    ]);
  };
  function opens(target) {
    while (target && target !== frame) {
      if (target.id === "start") return false; // The Typewriter puts Start in nav.
      if (target.id === "view" || target.tagName === "HEADER" || target.tagName === "NAV") return true;
      target = target.parentNode;
    }
    return false;
  }
  function beforeAction(e) {
    if (e.target.id === "display") return;
    if (!check() || state.day !== day()) {
      if (!blocked) tick();
      // A new day began since the last tick. A tap that only opens something
      // still means the same thing. Any other tap may aim at yesterday's rows.
      if (!blocked && !checking && state.day === day() && e.type === "click" && opens(e.target)) return;
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }
  frame.addEventListener("click", beforeAction, true);
  frame.addEventListener("submit", beforeAction, true);
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden && window.state && !blocked) tick();
  });
}
