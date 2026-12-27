// The Kindle's own panel cannot open over another app, so the desk has one.
// Swipe down from the top edge, or tap the date. The panel is in the page only
// while it is open, because other sheets wait for any dialog they can find.
function deskPull(light, exit, finger) {
  "use strict";
  var MAX = 24, box = document.createElement("div"), frame = el("frame"), date = el("date"), level = null, wanted = null, busy = false, sliding = false, from = null, battery = null, note = "", swiped = 0;
  box.id = "pull";
  box.setAttribute("role", "dialog");
  box.setAttribute("aria-label", "Kindle controls");
  document.body.setAttribute("data-pull", "");
  date.setAttribute("role", "button");
  date.setAttribute("aria-haspopup", "dialog");
  date.setAttribute("title", "Kindle controls");
  date.tabIndex = 0;
  function shown() { return !!box.parentNode; }
  function button(parent, text, run, name) {
    var b = addNode(parent, "button", "", text);
    b.type = "button";
    if (name) b.setAttribute("aria-label", name);
    b.onclick = run;
    return b;
  }
  function bars() {
    var cells = box.querySelectorAll(".cell"), i;
    for (i = 0; i < cells.length; i++) {
      cells[i].className = level !== null && level >= (i || 0.5) * 2 ? "cell on" : "cell";
      cells[i].setAttribute("aria-pressed", String(level !== null && Math.ceil(level / 2) === i));
    }
    box.querySelector(".level").textContent = note || (level === null ? "" : level ? level + " of " + MAX : "Off");
  }
  function charge() { box.querySelector(".power").textContent = battery === null ? "" : "Battery " + battery + "%"; }
  // One request at a time, so the light always ends where the last tap or the
  // finger ended.
  function ask(value) {
    if (value !== "") level = Number(value);
    note = "";
    bars();
    wanted = String(value);
    if (!busy) tell();
  }
  function tell() {
    var value = wanted;
    wanted = null;
    busy = true;
    light(value, function (code, data) {
      busy = false;
      if (wanted !== null) return tell();
      var good = code === 200 && data && typeof data.light === "number";
      level = good ? data.light : null;
      note = good ? "" : "Not available";
      if (shown()) bars();
    });
  }
  // One tap moves one cell. The Kindle's own smaller steps cannot be seen:
  // from 4 to 5 its light grows from 19 to 20, out of 2399.
  function step(by) {
    return function () {
      if (level !== null) ask(Math.max(0, Math.min(MAX, 2 * (by > 0 ? Math.floor(level / 2) + 1 : Math.ceil(level / 2) - 1))));
    };
  }
  // The cell under a finger, or null when it is outside the bar.
  function under(place) {
    var cells = box.querySelectorAll(".cell"), a = cells[0].getBoundingClientRect(), b = cells[cells.length - 1].getBoundingClientRect(),
      x = place.x * window.innerWidth, y = place.y * window.innerHeight, turn = turned(),
      part = turn === "left" ? (a.bottom - y) / (a.bottom - b.top) : turn === "right" ? (y - a.top) / (b.bottom - a.top) : (x - a.left) / (b.right - a.left);
    return Math.floor(part * cells.length);
  }
  // Follow the finger until it lifts. A slide counts once it is on the bar, so
  // an untidy tap on + does not jump to full light.
  function slide() {
    if (sliding) return;
    var tries = 0, still = 0, last = "", on = false;
    sliding = true;
    (function look() {
      finger(function (code, place) {
        if (!shown() || code !== 200 || !place) { sliding = false; return; }
        // A lift can get lost. A finger that rests for five seconds is done.
        still = last === place.x + " " + place.y ? still + 1 : 0;
        last = place.x + " " + place.y;
        if (place.seen) {
          var cell = under(place);
          on = on || cell >= 0 && cell <= MAX / 2;
          cell = 2 * Math.max(0, Math.min(MAX / 2, cell));
          if (on && cell !== level) ask(cell);
        }
        if (place.down && still < 100 || !place.seen && ++tries < 10) window.setTimeout(look, 40);
        else sliding = false;
      });
    }());
  }
  function close() {
    if (!shown()) return;
    frame.removeChild(box);
    box.innerHTML = "";
  }
  function open() {
    // Leave a question or another sheet alone.
    if (shown() || frame.hidden || document.querySelector('[role="dialog"]')) return;
    // Upright pages scroll the window. Turned ones scroll the frame.
    box.style.top = (window.pageYOffset || 0) + frame.scrollTop + "px";
    var row = addNode(box, "p", "pullTop"), i;
    addNode(row, "b", "", "Brightness");
    addNode(row, "span", "level", "").setAttribute("role", "status");
    addNode(row, "span", "power", "");
    charge();
    row = addNode(box, "div", "pullLight");
    button(row, "−", step(-1), "Darker").className = "step";
    for (i = 0; i <= MAX / 2; i++) (function (value) {
      button(row, "", function () { ask(value); }, "Brightness " + value).className = "cell";
    }(i * 2));
    button(row, "+", step(1), "Brighter").className = "step";
    row = addNode(box, "div", "pullKeys");
    button(row, "Sync now", function () { close(); el("peerSync").click(); if (el("peerNow").offsetHeight) el("peerNow").click(); });
    button(row, "Faces", function () { close(); page("watches"); });
    button(row, "Themes", function () { close(); page("themes"); });
    button(row, "Exit desk", function () { close(); exit(); });
    button(box, "Close", close).className = "pullClose";
    frame.appendChild(box);
    // A level still on its way is newer than anything the Kindle would answer.
    if (wanted === null) ask("");
    else bars();
    // Start watching the glass now, so the first slide is seen from its start.
    finger(function () {});
  }
  // The page stands upright while someone types.
  function turned() { return !document.body.hasAttribute("data-writing") && document.body.getAttribute("data-rotation"); }
  // Distance from the page's own top edge, whichever way the desk is turned.
  function depth(point) {
    var turn = turned();
    return turn === "left" ? point.clientX : turn === "right" ? window.innerWidth - point.clientX : point.clientY;
  }
  function start(e) {
    var many = e.touches && e.touches.length > 1, y = depth(e.touches ? e.touches[0] : e);
    if (e.touches) swiped = 0;
    if (frame.hidden) close();
    from = many || frame.hidden ? null : shown() || y < 60 ? y : null;
  }
  function move(e) { if (from !== null && !shown()) e.preventDefault(); }
  function end(e) {
    if (from === null) return;
    var by = depth(e.changedTouches ? e.changedTouches[0] : e) - from;
    from = null;
    if (shown() ? by < -50 : by > 50) {
      swiped = new Date().getTime();
      if (shown()) close();
      else open();
    }
  }
  document.addEventListener("touchstart", start, true);
  document.addEventListener("touchmove", move, true);
  document.addEventListener("touchend", end, true);
  document.addEventListener("touchcancel", function () { from = null; }, true);
  document.addEventListener("mousedown", start, true);
  document.addEventListener("mouseup", end, true);
  // One swipe moves the page by most of a screen, whatever part of it scrolls.
  function turnPage(node, down) {
    var part = down > 0 ? -0.8 : 0.8, was;
    // Old WebKit names the text under the finger, not the element around it.
    if (node && node.nodeType === 3) node = node.parentNode;
    for (; node && node.nodeType === 1 && node !== document.body && node !== document.documentElement; node = node.parentNode) {
      if (!/auto|scroll/.test(getComputedStyle(node).overflowY)) continue;
      was = node.scrollTop;
      node.scrollTop = was + Math.round(node.clientHeight * part);
      if (node.scrollTop !== was) return;
    }
    // A turned desk scrolls only inside its frame. A question that covers the
    // desk must not move the page behind it.
    if (!/left|right/.test(turned()) && !document.querySelector('[role="dialog"], #editConflict')) window.scrollBy(0, Math.round(window.innerHeight * part));
  }
  // The Kindle sends no touch or mouse events for a swipe. It sends one wheel
  // event, about 70 pixels after the finger went down. Left to the browser,
  // that event scrolls by only 40 pixels.
  document.addEventListener("mousewheel", function (e) {
    var turn = turned(), down = turn === "left" ? e.wheelDeltaX : turn === "right" ? -e.wheelDeltaX : e.wheelDeltaY;
    if (frame.hidden) close();
    if (!down) {
      if (shown() && box.querySelector(".pullLight").contains(e.target.nodeType === 3 ? e.target.parentNode : e.target)) {
        e.preventDefault();
        slide();
      }
      return;
    }
    e.preventDefault();
    if (shown()) {
      if (down < 0) close();
      return;
    }
    if (down > 0 && depth(e) <= 130) open();
    if (!shown()) turnPage(e.target, down);
  }, true);
  // A tap beside the panel only closes it.
  document.addEventListener("click", function (e) {
    if (frame.hidden) return close();
    // Old WebKit can send a click 300 ms after a swipe has ended. A real tap
    // starts with a finger, which clears the mark.
    var late = Math.abs(new Date().getTime() - swiped) < 600;
    if (shown() && !late && box.contains(e.target)) return;
    if (shown() || late) {
      e.preventDefault();
      e.stopPropagation();
      if (!late) close();
    } else if (e.target === date || e.target === date.parentNode) open();
  }, true);
  document.addEventListener("keydown", function (e) {
    if (e.keyCode === 27 && shown()) {
      close();
      date.focus();
    } else if (e.target === date && (e.keyCode === 13 || e.keyCode === 32)) {
      e.preventDefault();
      open();
      if (shown()) box.querySelector("button").focus();
    }
  }, true);
  return {
    battery: function (value) {
      if (typeof value !== "number" || value < 0 || value > 100) return;
      battery = value;
      if (shown()) charge();
    },
    close: close
  };
}
