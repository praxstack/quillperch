// The sync button on the desk and the small page behind it. The page never
// receives an address or a key.
function deskPeer(ask, left, unsaved, view, pairAsk) {
  // The Mac's Kindle layout drops this mark later, so read it once, now.
  // The helper on another computer pairs with a Kindle just as a Mac does.
  var helper = document.body.hasAttribute("data-helper");
  var onMac = helper || document.body.hasAttribute("data-native-mac");
  var other = onMac ? "Kindle" : "Mac", state = "", last = 0, busy = false, result = "", synced = "";
  var button = document.createElement("button"), feed = document.getElementById("feed");
  var panel = document.getElementById("peerPanel");
  button.id = "peerSync";
  feed.insertBefore(button, document.getElementById("connect"));
  function make(tag, id) {
    var item = document.createElement(tag);
    if (id) item.id = id;
    panel.appendChild(item);
    return item;
  }
  function text(item, value) {
    if (helper) value = value.replace(/\bMac\b/g, "computer");
    if (item.textContent !== value) item.textContent = value;
  }
  // The reader's old engine never looks again at :empty, so hide lines here.
  function line(item, value) { text(item, value); item.style.display = value ? "" : "none"; }
  make("h1").textContent = other + " sync";
  var notesProblem = "", notes = make("p", "peerNotes");
  var words = make("p", "peerWords"), when = make("p", "peerWhen"), now = make("button", "peerNow"),
    told = make("p", "peerTold"), more = make("button", "peerLeft");
  var sendingPicture = false, picture = onMac ? null : make("button", "peerPicture");
  function deviceButton(id, label, action, success) {
    var item = make("button", id);
    item.textContent = label;
    item.onclick = function () {
      if (busy) return;
      item.disabled = true;
      ask(action, function (code) {
        item.disabled = false;
        result = code === 204 ? success : "Could not save that change. Check the space on your Kindle.";
        line(told, result);
      });
    };
  }
  if (view && view.usb) {
    deviceButton("peerReport", "Save report", "report", "Report saved. Look for Pixel-report on your Kindle drive.");
    if (view.previous) deviceButton("peerBack", "Go back", "back", "Exit and open the desk again to use the previous version. Your work stays here.");
  }
  // Only a helper that can pair says so, and only on the reader.
  var canPair = false, pad, join, part, doubt = ""; // a pairing only the Mac can confirm
  // Unpairing waits for a second tap, for as long as this is on the page.
  var warning = "This ends the link with your Mac. Your work stays on both. Tap again to unpair.";
  if (pairAsk && !onMac) {
    join = make("button", "peerPair");
    part = make("button", "peerUnpair");
    join.textContent = "Pair a Mac";
    join.style.display = part.style.display = "none";
    pad = deskPair(panel, pairAsk, function (words, unsure) {
      if (words) result = words;
      doubt = unsure ? words : "";
      // Someone may be reading another page by now.
      if (panel.style.display === "block") {
        panel.parentNode.scrollTop = 0;
        window.scrollTo(0, 0);
      }
      draw();
      status();
    });
    join.onclick = function () { if (!busy) { result = ""; pad.open(); } };
    part.onclick = function () {
      if (busy) return;
      if (result !== warning) { result = warning; draw(); return; }
      busy = true;
      result = "";
      draw();
      pad.unpair(function (words) { finish(words); status(); });
    };
  }
  var generation = 0, wished = false; // Sync now, before the first news of the other device
  function status() {
    var request = ++generation;
    ask("", function (code, news) {
      if (request !== generation) return;
      take(code, news);
      draw();
      if (wished && canSync()) now.onclick();
      wished = false;
    });
  }
  function clearDesk() {
    return !document.hidden && !el("frame").hidden && !el("home").hidden &&
      el("edit").style.display === "none" && el("panel").style.display === "none" &&
      el("view").hidden && (!el("keyboardBack") || el("keyboardBack").hidden) &&
      !document.body.hasAttribute("data-writing") &&
      !Array.prototype.some.call(document.querySelectorAll("form,input,textarea"), function (field) {
        return field.offsetWidth || field.offsetHeight;
      }) &&
      !document.querySelector('[role="dialog"],[role="alert"],body > [role="status"]:not([hidden])');
  }
  if (picture) {
    picture.textContent = "Send a picture to the Mac";
    picture.onclick = function () {
      if (busy || !connected()) return;
      var editor = el("edit").style.display === "block", originalDay = window.state.day;
      generation++;
      busy = sendingPicture = true;
      result = "";
      draw();
      if (editor) show("edit", false);
      page("home");
      function restore() {
        if (editor && window.state.day === originalDay && el("edit").style.display === "none") show("edit", true);
      }
      // Let WebKit paint the desk before reading the display.
      setTimeout(function () {
        if (!connected() || !clearDesk()) {
          if (clearDesk()) page("peerPanel");
          restore();
          finish("Picture not sent.");
          return;
        }
        // The helper reads the framebuffer asynchronously. Keep forms and
        // overlays off the display until it has finished, even on a late tap.
        var guard = document.createElement("style");
        guard.textContent = 'body > :not(#frame), form, input, textarea, #panel, #view, #keyboardBack, [role="dialog"], [role="alert"] {display:none !important}';
        document.head.appendChild(guard);
        ask("picture", function (code, news) {
          document.head.removeChild(guard);
          if (clearDesk()) page("peerPanel");
          restore();
          finish(code === 200 && news && news.sent === true ? "Sent" : "The Mac did not confirm the picture.");
        });
      }, 650);
    };
  }
  function connected() { return state === "connected" || state === "timer" || state === "captures"; }
  var waiting = "Not synced. Some changes here are not saved yet.";
  words.setAttribute("role", "status");
  told.setAttribute("role", "status");
  more.textContent = "See text that did not fit";
  more.onclick = function () { var open = left(); if (open) open(); };

  function lastTime() {
    if (!last) return "Not synced since this desk was opened.";
    var iso = new Date(last * 1000 + utcShift).toISOString();
    return "Last synced " + (iso.slice(0, 10) === day() ? "today" : iso.slice(0, 10)) + " at " + timeText(iso.slice(11, 16)) + ".";
  }
  function canSync() { return !!state && state !== "pair" && state !== "managed"; }
  function draw() {
    text(button, busy && !sendingPicture ? "Syncing" : notesProblem ? "Check notes" : {
      connected: other + " connected",
      timer: other + " connected",
      captures: "Thought lists full",
      away: other + " away",
      clock: "Check clock",
      copy: "Not synced",
      update: "Not synced",
      deaf: "Not synced",
      managed: "Sync off",
      pair: "Pair again"
    }[state] || other + " sync: off");
    button.setAttribute("data-state", busy && !sendingPicture ? "busy" : state || "off");
    if (panel.style.display !== "block") return;
    line(notes, notesProblem);
    var pending = unsaved();
    if (!busy && result === (pending ? synced : waiting)) result = "";
    line(words, pending ? "Some changes here are not saved yet. Keep this desk open." : {
      connected: "Your " + other + " is connected. This desk is saved here and on your " + other + ". Changes on one show on the other.",
      captures: "Your thought lists are full. Tick some off on either device.",
      timer: "Your " + other + " is connected. Everything is shared except the timer. Update Quillperch on your " + other + " to share timers of any length.",
      away: "Your " + other + " is away. Everything is saved here and will be shared when it is back.",
      clock: "The clocks do not match, so nothing is shared. Check the date and time on your Mac and Kindle. Everything is saved here.",
      copy: "Nothing is shared now. Your Mac or Kindle could not save the shared desk. Free some space on your Mac and Kindle, then sync again.",
      update: "Nothing is shared now. Your Mac and Kindle cannot read each other's desk. Update Quillperch on both, then sync again. Everything is saved here.",
      deaf: "Your Mac cannot listen for your Kindle, so nothing is shared. Another copy of Quillperch may be open, perhaps in another account on this Mac. Quit it, or restart your Mac. Everything is saved here.",
      managed: "Turned off by your organisation. Your work is saved here.",
      pair: "The link between your Mac and Kindle has ended. Check that the date is right on both. If it is, unpair and pair them again. Everything is saved here."
    }[state] || "Sync is off. Your work is saved here. To turn it on, " + (helper ? "run pixel pair --code in a terminal." : onMac ? "choose Pair a Kindle in the Quillperch menu." : canPair ? "pair this Kindle with your Mac." : "pair your Kindle and Mac."));
    line(when, state ? lastTime() : "");
    text(now, busy ? "Syncing" : "Sync now");
    now.disabled = busy;
    if (picture) {
      picture.style.display = connected() ? "" : "none";
      picture.disabled = busy;
    }
    now.style.display = canSync() ? "" : "none";
    line(told, result);
    more.style.display = left() ? "" : "none";
    if (!pad) return;
    join.style.display = canPair && !state ? "" : "none";
    part.style.display = canPair && state && state !== "managed" ? "" : "none";
    text(part, result === warning ? "Unpair now" : "Unpair this Kindle");
    part.disabled = busy;
  }
  // A question about one state must not be answered in another.
  function change(value) {
    if (value === state) return;
    if (result === warning) result = "";
    state = value;
  }
  function take(code, news) {
    if (code !== 200 || !news) return false;
    change(news.peer || "");
    last = news.last || 0;
    canPair = news.pair === true;
    notesProblem = news.notesProblem || "";
    return true;
  }
  button.onclick = function () {
    result = "";
    wished = false;
    if (pad) pad.leave();
    page("peerPanel");
    draw();
    if (!busy) status();
  };
  function finish(text) { busy = sendingPicture = false; result = text; draw(); }
  // A change that is not saved cannot be shared. Give a save half a second.
  function begin(tries) {
    if (unsaved()) {
      if (tries) setTimeout(function () { begin(tries - 1); }, 100);
      else finish(waiting);
      return;
    }
    ask("now", function (code, news) {
      var known = take(code, news);
      synced = state === "captures" ? "Everything else is shared." :
        state === "timer" ? "Synced. Both desks share everything except the timer." : "Synced. Both desks are the same.";
      finish(!known ? "This desk did not answer. Try again." :
        unsaved() ? waiting :
        news.done ? synced :
        state === "copy" ? "Not synced. The shared desk could not be saved." :
        state === "update" ? "Not synced. Update Quillperch on both." :
        state === "clock" ? "Not synced. The clocks do not match." :
        state === "deaf" ? "Not synced. " + (onMac ? "This" : "Your") + " Mac cannot listen for the Kindle. Quit any other copy of Quillperch." :
        connected() ? "Still syncing. Try again in a moment." :
        "No answer from your " + other + ". " + (onMac ?
          "Open the desk on your Kindle and check its Wi-Fi." :
          "Open Quillperch on your Mac and check that both use the same network."));
    });
  }
  now.onclick = function () {
    if (busy) return;
    if (!canSync()) { wished = true; return; }
    generation++;
    busy = true;
    result = "";
    draw();
    ask("save");
    begin(5);
  };
  draw();
  return {
    show: function (value, problem) {
      notesProblem = problem || "";
      var changed = value !== state;
      if (changed) generation++;
      change(value);
      // Only news of the Mac itself answers that doubt.
      if (changed && !busy && (!doubt || result !== doubt || connected())) result = "";
      draw();
      if (changed && panel.style.display === "block" && !busy) status();
    },
    draw: draw
  };
}
