// Pair this Kindle with a Mac: a code, ten digits and one button. The code
// stays in this page until it is sent to the helper on this device.
function deskPair(panel, ask, finished) {
  var shared = "Paired. This desk is now shared with your Mac.";
  var most = 14, code = "", need = 0, working = false, open = false, timer, poll = 0;
  var attempt = 0, heard = true, cancelled = 0; // the code sent last, its answer, and the one to stop
  function make(parent, tag, id, words) {
    var item = document.createElement(tag);
    if (id) item.id = id;
    if (words) item.textContent = words;
    parent.appendChild(item);
    return item;
  }
  function text(item, value) { if (item.textContent !== value) item.textContent = value; }
  var pad = make(panel, "div", "joinPad");
  var side = make(pad, "div", "joinSide"), keys = make(pad, "div", "joinKeys");
  make(side, "h1", "", "Pair a Mac");
  var words = make(side, "p", "joinWords"), shown = make(side, "div", "joinCode");
  words.setAttribute("role", "status");
  var help = "On your Mac, open the Quillperch menu and choose Pair a Kindle. Type the code it shows.";
  function key(label, name, act) {
    var item = make(keys, "button", "", label);
    if (name) item.setAttribute("aria-label", name);
    item.onclick = function () { if (!working) { act(); draw(); } };
    return item;
  }
  function digit(value) {
    key(value, "", function () { if (code.length < most) code += value; });
  }
  "123456789".split("").forEach(digit);
  key("Clear", "", function () { code = ""; });
  digit("0");
  key("Delete", "Delete the last digit", function () { code = code.slice(0, -1); });
  var go = make(keys, "button", "joinGo"), cancel = make(keys, "button", "joinCancel", "Cancel");

  function draw() {
    var all = code, groups;
    while (all.length < need) all += "_";
    groups = all.match(/.{1,3}/g) || [];
    text(shown, groups.join(" ") || "_");
    shown.setAttribute("aria-label", code ? "Code " + code.split("").join(" ") : "No digits yet");
    shown.className = all.length > 11 ? "long" : "";
    text(go, working ? "Pairing" : "Pair");
    go.disabled = working || code.length < (need || 7);
    pad.className = working ? "working" : "";
  }
  // Without pad the answer is only used to learn how long a code is here.
  function take(status, news) {
    if (status !== 200 || !news) {
      working = false;
      text(words, "This desk did not answer. Try again.");
      draw();
      return;
    }
    need = news.digits || 0;
    var before = working;
    working = news.state === "working";
    if (working) {
      text(words, "Pairing with your Mac. This can take a minute.");
      wait();
    } else if (news.state === "paired" && before) {
      close();
      finished(shared);
      return;
    } else if (before && news.reason === "unconfirmed") {
      close();
      finished(news.message, true);
      return;
    } else if (before) {
      text(words, news.message || help);
      // Keep digits that may need only one correction.
      if (news.reason !== "absent" && news.reason !== "cut" && news.reason !== "length") code = "";
    }
    draw();
  }
  function send(body, answered) {
    var mine = ++poll;
    clearTimeout(timer);
    ask(body, function (status, news) {
      if (answered) answered();
      if (mine === poll) take(status, news);
    });
  }
  function wait() { timer = setTimeout(function () { send(""); }, 1000); }
  go.onclick = function () {
    if (go.disabled) return;
    working = true;
    text(words, "Pairing with your Mac. This can take a minute.");
    draw();
    var mine = ++attempt;
    heard = false;
    send("code " + code, function () {
      if (mine !== attempt) return;
      heard = true;
      // Cancel overtook the code, found nothing to stop, and pairing began.
      if (cancelled === mine) stop(true);
    });
  };
  function close() {
    open = working = false;
    poll++;
    clearTimeout(timer);
    code = "";
    panel.className = "";
    draw();
  }
  function stop(again) {
    var mine = attempt;
    ask("stop", function (status, news) {
      if (mine !== attempt) return;
      news = status === 200 && news || {};
      var unsure = news.reason === "unconfirmed", words = news.state === "paired" ? shared : unsure ? news.message : "";
      if (words || !again) finished(words, unsure);
    });
  }
  cancel.onclick = function () {
    var ended = working;
    close();
    // It can come too late. Then this Kindle is paired, and that has to be said.
    if (!ended) { finished(""); return; }
    if (!heard) cancelled = attempt;
    stop();
  };
  draw();
  return {
    open: function () {
      if (open) return;
      open = true;
      code = "";
      text(words, help);
      panel.className = "pairing";
      send("");
      draw();
    },
    // Leaving the page forgets the digits. An exchange that began goes on.
    leave: function () { if (open && !working) close(); },
    isOpen: function () { return open; },
    unpair: function (done) {
      ask("unpair", function (status, news) {
        done(status !== 200 || !news ? "This desk did not answer. Try again." :
          news.paired ? news.message : "Unpaired. Everything is still saved here. If your Mac still shows a Kindle, unpair it there too.");
      });
    }
  };
}
