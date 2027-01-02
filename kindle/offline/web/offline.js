// Loaded in place of the hosted entry point. Never start a blank desk after
// a failed bootstrap, or fall back to browser storage or a network address.
(function () {
  "use strict";
  var grant = location.hash.slice(1);
  history.replaceState(null, "", "/");
  var frame = document.getElementById("frame");
  // The desk helper on a computer without the Mac app serves this page.
  var helper = document.body.hasAttribute("data-helper");
  var banner = document.createElement("div");
  banner.id = "deskNotice";
  banner.setAttribute("role", "status");
  banner.style.cssText = "position:fixed;z-index:10;bottom:0;left:0;right:0;border-top:2px solid;background:white;color:black;padding:10px;font-size:18px";
  document.body.insertBefore(banner, frame);
  var version, sequence, prefix, token, displayKey, tracked, sending, failed, closing;
  var queue = [], savedRevision, closed = false;
  // Things to tell once nothing more urgent is on the banner.
  var kept = [], pairDays = -1, told = {}, telling = false;
  var keptRequest, draftNotice, repairNotice;
  function openKept() {
    var shown = kept.slice();
    told.kept = true;
    say("");
    showKept(shown, function () {
      shown.forEach(function (entry) {
        send("kept", token, entry.name, function (code) {
          if (code === 204) {
            kept = kept.filter(function (item) { return item.name !== entry.name; });
            if (keptRequest) keptRequest.push(entry.name);
          } else told.kept = false;
          if (banner.hidden || telling) say("");
          peerPage.draw();
        });
      });
    });
  }
  function say(message, action, label) {
    telling = !message && !failed && !closing;
    if (telling && repairNotice) {
      message = "One of the two saved copies of your desk was damaged. It was rebuilt from the other. Check your latest change. ";
      action = function () { repairNotice = false; send("kept", token, "rebuilt", function () {}); say(""); };
      label = "Close";
    } else if (telling && draftNotice) {
      message = "Some drafts could not be read. We kept the original file. ";
      action = function () { draftNotice = false; say(""); };
      label = "Close";
    } else if (telling && kept.length && !told.kept) {
      message = "Some text did not fit when your Mac and Kindle were joined. ";
      action = openKept;
      label = "See it";
    } else if (telling && pairDays >= 0 && !told.pair) {
      message = "The link between your Mac and Kindle ends " +
        (pairDays < 1 ? "today" : pairDays < 2 ? "tomorrow" : "in " + pairDays + " days") + ". Pair them again to keep sharing. ";
      action = function () { told.pair = true; say(""); };
      label = "Close";
    } else telling = false;
    banner.hidden = !message;
    banner.textContent = message || "";
    if (action) {
      var button = document.createElement("button");
      button.style.minWidth = button.style.minHeight = "44px";
      button.textContent = label;
      button.onclick = action;
      banner.appendChild(button);
    }
  }
  function send(route, key, body, callback) {
    if (closed) return;
    var request = new XMLHttpRequest();
    request.open("POST", "/v2/" + route);
    request.setRequestHeader("X-Pixel", key);
    if (route === "drafts") request.setRequestHeader("X-Pixel-Draft", String(++draftNumber));
    request.timeout = route === "connect" ? 42000 : route === "exit" ? 32000 : route === "changes" ? 28000 : 15000;
    request.onloadend = function () {
      if (closed) return;
      if ((request.status === 403 || request.status === 401) && /^(changes|refresh|commands|kept)$/.test(route) &&
          window.readerDesk && window.readerDesk.agenda) window.readerDesk.agenda.revoke();
      var response;
      try { response = JSON.parse(route === "lease" ? request.getResponseHeader("X-Pixel-Power") : request.responseText); } catch (ignore) {}
      callback(request.status, response);
    };
    request.send(body);
    return request;
  }
  // The save state takes the place of the sync button whenever something is not
  // saved yet. A quick save would only make the reader's screen flash.
  var slow;
  function status(text) {
    var button = document.getElementById("connect");
    button.textContent = text;
    button.disabled = false;
    clearTimeout(slow);
    if (text === "Saving…") slow = setTimeout(showStatus, 1000);
    else showStatus();
  }
  function showStatus() {
    var button = document.getElementById("connect");
    var saved = button.textContent === "Saved here";
    button.style.display = saved && !document.body.hasAttribute("data-delivery") ? "none" : "";
    document.getElementById("peerSync").style.display = saved ? "" : "none";
    if (peerPage) peerPage.draw();
  }
  var draftNumber = 0, checkpointTimer, lastDraft = "{}", savingLocal, draftFailed;
  var draftTimer, sleepReady, exitRequested, pendingLaunch, watched = false;
  function unsaved() {
    return !!(draftTimer || savingLocal || draftFailed || sending || queue.length || failed);
  }
  // A reused tab can be locked, in recovery or left behind by a dead helper.
  // A fragment-only navigation needs a fresh document to exchange the grant.
  window.addEventListener("hashchange", function () {
    if (!/^#[0-9a-f]{48}$/.test(location.hash)) return;
    if (unsaved()) {
      // Only an explicit discard may open the replacement session. Never
      // replay an old command into a different helper or persist its grant.
      pendingLaunch = location.hash;
      history.replaceState(null, "", "/");
      if (!failed) say("Finish saving your edits before reopening the desk.");
      return;
    }
    location.reload();
  });
  // Other writers: the paired device and the command line. "stale" means the
  // helper holds a newer desk than this page shows.
  var listener, heard, misses = 0, latest, stale = false, pulling = false, ended = false;
  var peerPage, peer = "", calendars = "0", ready = false;
  function newer(a, b) { return a.length === b.length ? a > b : a.length > b.length; }
  function same(a, b) { return JSON.stringify(a) === JSON.stringify(b); }
  function busy() {
    return !ready || sending || queue.length || failed || closing || closed || exitRequested ||
      window.readerDesk.hasPrompt() || window.readerDesk.blocked();
  }
  function askKept() {
    // A listing already in flight can still contain a just-dismissed file.
    var dismissed = keptRequest = [];
    send("kept", token, "", function (code, news) {
      if (dismissed !== keptRequest) return;
      keptRequest = null;
      if (code !== 200 || !news || !news.kept) return;
      news.kept = news.kept.filter(function (entry) { return dismissed.indexOf(entry.name) < 0; });
      // Drawing the same banner again would flash the reader's screen.
      if (same(news.kept, kept) && news.pairDays === pairDays) return;
      if (news.kept.some(function (entry) {
        return !kept.some(function (previous) { return previous.name === entry.name; });
      })) told.kept = false;
      kept = news.kept;
      pairDays = news.pairDays;
      if (banner.hidden || telling) say("");
      peerPage.draw();
    });
  }
  function hear(revision) {
    if (typeof revision === "string" && newer(revision, latest || version)) latest = revision;
    if (latest && newer(latest, version)) stale = true;
  }
  function showPeer(state, problem) {
    peer = state || "";
    peerPage.show(peer, problem);
  }
  function listen() {
    if (listener || ended || closing || closed || !ready) return;
    heard = Date.now();
    var mine = send("changes", token, (latest && newer(latest, version) ? latest : version) + " " + peer + " " + calendars, function (code, news) {
      if (mine !== listener) return;
      listener = null;
      if (code === 200 && news && news.revision) {
        misses = 0;
        // A save of our own may still be waiting for its answer.
        if (sending) latest = latest && newer(latest, news.revision) ? latest : news.revision;
        else hear(news.revision);
        if (news.agenda && news.agenda !== calendars) {
          calendars = news.agenda;
          window.readerDesk.agenda.refresh(true);
        }
        showPeer(news.peer, news.notesProblem);
        pull();
        listen();
        askKept();
      } else if (code === 403) {
        ended = true; // Another window took over. Saving here explains it.
      } else {
        setTimeout(listen, Math.min(15000, 500 * Math.pow(2, misses++)));
      }
    });
    listener = mine;
  }
  // Sleep can leave a request that never ends. Start again when it is overdue.
  function revive() {
    if (listener && (Date.now() - heard > 30000 || Date.now() < heard)) {
      var old = listener;
      listener = null;
      old.abort();
      misses = 0;
    }
    listen();
    pull();
  }
  function pull() {
    if (!stale || pulling || ended || busy()) return;
    if (draftTimer) { flushDraft(); return; }
    if (JSON.stringify(window.state) !== tracked) { window.save(); return; }
    pulling = true;
    send("refresh", token, "", function (code, view) {
      pulling = false;
      if (code === 403) { ended = true; return; }
      if (code !== 200 || !view || !view.state) return;
      // Typing or a save during the request goes first. Its end pulls again.
      if (busy() || newer(version, view.revision)) return;
      if (draftTimer || JSON.stringify(window.state) !== tracked) { pull(); return; }
      adopt(view);
    });
  }
  // Show the newest desk. Replace only what changed, redraw only what shows it,
  // and never touch a field somebody is typing in.
  function adopt(view) {
    var state = window.state, fresh = view.state, changed = {}, key;
    var local = localDrafts();
    Object.keys(local).forEach(function (name) {
      if (!fresh.drafts) fresh.drafts = {};
      fresh.drafts[name] = local[name];
    });
    version = view.revision;
    sequence = view.sequence;
    stale = !!latest && newer(latest, version);
    for (key in state) if (!(key in fresh)) { changed[key] = true; delete state[key]; }
    for (key in fresh) if (!same(state[key], fresh[key])) { changed[key] = true; state[key] = fresh[key]; }
    tracked = JSON.stringify(state);
    if (savedRevision) savedRevision(version);
    var focus = document.activeElement, frameTop = frame.scrollTop, holder = focus, place = -1;
    while (holder && holder !== document.body && (holder === focus || !holder.id)) holder = holder.parentNode;
    if (holder && holder !== document.body) place = controls(holder).indexOf(focus);
    if (changed.day && window.el("edit").style.display === "block") window.show("edit", false);
    if (changed.tasks || changed.done || changed.drafts || changed.day) window.rows();
    if (changed.day || changed.solar || changed.sun || changed.format) window.daylight(state.sun);
    redraw(changed);
    window.tick();
    if (focus !== document.activeElement && !document.body.contains(focus) && place >= 0) {
      var again = controls(document.getElementById(holder.id))[place];
      if (again) again.focus();
    }
    frame.scrollTop = frameTop;
  }
  function controls(parent) {
    return Array.prototype.slice.call(parent.querySelectorAll("button,input,textarea"));
  }
  function redraw(changed) {
    function open(id) { return window.el(id).style.display === "block"; }
    // These rebuild a panel but also navigate to it, which would move the
    // focus and close the keyboard. Only the rebuilding is wanted here.
    function quietly(draw) {
      var page = window.page;
      window.page = function () {};
      try { draw(); } finally { window.page = page; }
    }
    // Only what this page shows. A timer or a tick on the Mac redrew it all.
    if (open("watches") && ["face", "slot", "dial", "digits", "format", "rotation", "awake", "quote", "quotePick", "quoteStep", "myQuotes", "hide", "sun", "solar", "day"].some(function (key) { return changed[key]; })) window.watchOptions();
    if (open("themes")) window.themes.forEach(function (theme, i) {
      var button = window.el("choices").children[i], on = window.state.theme === theme[0];
      if (!button) return;
      button.className = on ? "selected" : "";
      button.setAttribute("aria-pressed", String(on));
    });
    if (open("review") && (changed.reviews || changed.extra)) {
      // Cards may have moved. Keep the open card and its shown answer while it
      // is still due.
      var card = window.active && window.due().filter(function (item) {
        return item.question === window.active.question && item.answer === window.active.answer;
      })[0];
      if (card) window.active = card;
      else quietly(window.review);
    }
    if (open("capturePanel") && (changed.captures || changed.pins || changed.tasks)) drawCaptures();
    if (open("schedule") && changed.events) quietly(window.schedule);
    if (open("week") && (changed.history || changed.day)) quietly(window.week);
    if (open("plan") && (changed.journal || changed.tomorrow || changed.tasks || changed.day)) quietly(window.plan);
  }
  function checkpoint() {
    clearTimeout(checkpointTimer);
    checkpointTimer = null;
    writeDrafts(window.state.drafts || {});
  }
  function localDrafts() {
    var drafts = window.state.drafts || {}, local = {};
    if (drafts.quote) local.quote = drafts.quote;
    if (drafts.solar) local.solar = drafts.solar;
    return local;
  }
  function writeDrafts(drafts) {
    var body = JSON.stringify(drafts), number = draftNumber + 1;
    if (body === lastDraft && !draftFailed) return;
    // Only these two editors have no second copy in the ordinary save.
    var previous = JSON.parse(lastDraft);
    savingLocal = !!(savingLocal || draftFailed || drafts.quote || drafts.solar || previous.quote || previous.solar);
    lastDraft = body;
    draftFailed = false;
    send("drafts", token, body, function (code) {
      if (draftNumber !== number) return;
      if (!savingLocal) {
        if (code !== 204) flushDraft();
        return;
      }
      savingLocal = false;
      draftFailed = code !== 204;
      if (draftFailed) flushDraft();
      if (!draftTimer) pump();
    });
  }
  function flushDraft() {
    if (!draftTimer) return;
    if (checkpointTimer) checkpoint();
    clearTimeout(draftTimer);
    draftTimer = null;
    window.save();
  }
  function captureDraft(event) {
    var form = event.target.form;
    if (!form || form.id === "pairForm") return;
    var data = window.state, get = window.el;
    var drafts = data.drafts || (data.drafts = {});
    if (form.id === "journal") {
      var base = window.planStart;
      drafts.plan = {day: window.planDay, notes: get("notes").value,
        tasks: Array.prototype.map.call(get("next").children, function (x) { return x.value; })};
      if (base.text) drafts.plan.was = base.text;
      if (base.tasks) drafts.plan.wasTasks = base.tasks.slice();
      if (base.tasks && !same(base.tasks, base.seen)) drafts.plan.seenTasks = base.seen.slice();
    } else if (form.id === "edit") {
      drafts["task" + window.editing] = {day: window.editingDay, value: get("task").value};
    } else if (form.id === "quoteForm") {
      drafts.quote = {quoteText: get("quoteText").value, quoteBy: get("quoteBy").value};
    } else if (form.id === "solarForm") {
      drafts.solar = {sunLatitude: get("sunLatitude").value, sunLongitude: get("sunLongitude").value};
    } else if (form.id === "addcard") {
      drafts.card = {q: get("q").value, a: get("a").value};
    } else if (form.id === "event") {
      // The helper refuses a longer draft, and one refusal blocks every save.
      var clip = function (id, most) { return String(get(id).value || "").slice(0, most); }, typed = clip("hour", 9);
      drafts.event = {when: clip("when", 10), hour: ((typeof clockTyped === "function" && clockTyped(typed)) || typed).slice(0, 5), title: clip("title", 60)};
    } else return;
    delayDraft();
  }
  function delayDraft(name) {
    // Never postpone the small write while the keys keep coming.
    if (!checkpointTimer) checkpointTimer = setTimeout(checkpoint, 150);
    clearTimeout(draftTimer);
    draftTimer = setTimeout(function () {
      // A slow save only needs the latest draft when it finishes.
      if (!sending || failed) flushDraft();
    }, name === "park" ? 500 : 250);
    if (!failed) status("Saving…");
  }
  var leaveUnsaved = false;
  function exit() {
    if (closing) return;
    if ((failed || draftFailed) && !leaveUnsaved) {
      // Exit used to do nothing here. With a full drive the owner was held in
      // the desk until a restart. Keep Retry, and add a way out beside it.
      if (banner.querySelector(".leave")) return;
      if (banner.hidden) {
        banner.textContent = "Your last change is not saved. ";
        banner.hidden = false;
      }
      var leave = document.createElement("button");
      leave.className = "leave";
      leave.style.minWidth = leave.style.minHeight = "44px";
      leave.style.marginLeft = "8px";
      leave.textContent = "Exit without saving";
      leave.onclick = function () { leaveUnsaved = true; exit(); };
      banner.appendChild(leave);
      return;
    }
    if (!leaveUnsaved) flushDraft();
    if (!leaveUnsaved && (sending || queue.length || savingLocal)) {
      exitRequested = true;
      say("Finishing your save…");
      return;
    }
    closing = true;
    if (window.readerDesk) window.readerDesk.closing = true;
    frame.hidden = true;
    if (watched) say("Restoring sleep settings and browser size…");
    send("exit", displayKey, "", function (code, result) {
      var uncertain = watched && (code === 0 ||
        (code === 503 && result && result.display === "uncertain"));
      if (code === 204 || uncertain) {
        closed = true;
        if (uncertain) {
          var notice = document.createElement("main");
          notice.id = "recovery";
          notice.setAttribute("role", "alert");
          var title = document.createElement("h1");
          title.textContent = "Check sleep settings";
          notice.appendChild(title);
          var text = document.createElement("p");
          text.textContent = "Could not confirm that sleep settings and browser size were restored. The screen may stay awake.";
          notice.appendChild(text);
          var next = document.createElement("p");
          next.className = "next";
          next.textContent = "Return to the reader menu. If the desk will not open again, restart your Kindle.";
          notice.appendChild(next);
          document.body.textContent = "";
          document.body.appendChild(notice);
        } else {
          document.body.textContent = helper ?
            "Desk closed. It still syncs with your Kindle. Open it again with: pixel open" :
            "Desk closed. Return to the reader menu.";
        }
      } else {
        closing = false;
        // The person kept working, so the next Exit saves and asks again.
        leaveUnsaved = false;
        if (window.readerDesk) window.readerDesk.closing = false;
        frame.hidden = !!document.getElementById("recovery");
        say(document.getElementById("recovery") ?
          "Exit unconfirmed. Reopen from the launcher if retry fails. " :
          "Exit was not confirmed. ", exit, "Retry exit");
        if (window.illustratedTap) window.illustratedTap.opened();
      }
    });
  }
  function pump() {
    if (failed || sending || closing) return;
    if (!queue.length) {
      if (draftTimer && !checkpointTimer) { flushDraft(); return; }
      if (draftFailed) {
        exitRequested = false;
        status("Unsaved");
        say("Your draft could not be saved. Keep this page open. ", function () {
          say("");
          writeDrafts(window.state.drafts || {});
        }, "Retry");
        return;
      }
      if (!draftTimer) writeDrafts(localDrafts());
      if (savingLocal) return;
      if (!draftTimer) pendingLaunch = null;
      status(draftTimer ? "Saving…" : "Saved here");
      if (sleepReady && !draftTimer) sleepReady();
      if (exitRequested) exit();
      else pull();
      return;
    }
    sending = queue.shift();
    status("Saving…");
    if (stale) rebase();
    else number();
  }
  // Text that found no room is kept beside the desk before anything replaces it.
  function number() {
    var op = sending.ops.filter(function (op) { return op.cut || op.cuts; })[0];
    if (op) {
      sending.body = null;
      var item = op.cuts ? op.cuts[0] : {day:op.name,text:op.cut};
      send("kept", token, JSON.stringify(item), function (code) {
        if (code !== 204) { unsent(code); return; }
        if (op.cuts) {
          op.cuts.shift();
          if (!op.cuts.length) delete op.cuts;
        } else delete op.cut;
        number();
        askKept();
      });
      return;
    }
    sending.seq = nextCounter(sequence);
    sending.id = prefix + ":" + sending.seq;
    sending.body = JSON.stringify({id:sending.id,seq:sending.seq,baseRevision:version,
      kind:"Commit",args:sending.ops});
    transmit();
  }
  // The desk changed elsewhere. Fit this edit to the newest one and send it
  // under a new number. The refused command was never applied.
  function rebase() {
    sending.body = null;
    send("refresh", token, "", function (code, view) {
      if (code !== 200 || !view || !view.state) { unsent(code); return; }
      version = view.revision;
      if (savedRevision) savedRevision(version);
      sequence = view.sequence;
      stale = true;
      sending.moved = (sending.moved || 0) + 1;
      var park = {queue: queue, typing: (window.state.drafts || {}).park};
      var ops = sending.moved > 8 ? null : rebaseEdits(sending.ops, JSON.parse(sending.before), view.state, park);
      if (!ops) { unsent(409); return; }
      if (!ops.length) {
        sending = null;
        say("");
        pump();
        return;
      }
      if (park.returned) {
        // The retry includes the latest typing. Do not replay earlier
        // snapshots of that draft over the returned words.
        queue = queue.filter(function (item) {
          item.ops = item.ops.filter(function (edit) {
            return edit.kind !== "AddCapture" && !((edit.kind === "SaveDraft" ||
              edit.kind === "DiscardDraft") && edit.name === "park");
          });
          return item.ops.length;
        });
        var snapshot = JSON.parse(tracked);
        snapshot.captures = window.state.captures = view.state.captures;
        if (!snapshot.drafts) snapshot.drafts = {};
        snapshot.drafts.park = park.returned;
        tracked = JSON.stringify(snapshot);
        window.returnThought(park.returned);
      }
      sending.before = JSON.stringify(view.state);
      sending.ops = ops;
      number();
    });
  }
  function transmit() {
    send("commands", token, sending.body, function (code, result) {
      if (code === 200 && result && result.id === sending.id &&
          result.seq === sending.seq && typeof result.revision === "string" &&
          (result.revision === version || result.revision === nextCounter(version))) {
        var changed = version !== result.revision;
        version = result.revision;
        if (changed && savedRevision) savedRevision(version);
        sequence = result.seq;
        sending = null;
        failed = false;
        hear(latest);
        say("");
        pump();
        return;
      }
      if (code === 409 && !pendingLaunch) {
        rebase();
        return;
      }
      unsent(code === 422 && sending.moved ? 409 : code);
    });
  }
  function unsent(code) {
    exitRequested = false;
    failed = true;
    status("Unsaved");
    var reason = code === 423 ? "Check clock. This save was blocked. Review your edits before reloading." :
      code === 409 ? "A newer copy exists. Keep this desk open." :
      code === 403 || code === 401 ? "Session expired. Keep this desk open." :
      code === 422 || code === 413 ? "Cannot save this record. Keep this desk open." :
      "Save unconfirmed. Keep this desk open.";
    if (pendingLaunch || [401,403,409,413,422,423].indexOf(code) >= 0) {
      say(reason + " ", function () {
        flushDraft();
        reviewDeskEdits([sending].concat(queue).map(function (item) { return item.ops; }),function () {
          closing = true;
          if (pendingLaunch) history.replaceState(null, "", "/" + pendingLaunch);
          location.reload();
        });
      }, "Review edits");
      return;
    }
    say(reason + " ", function () {
      if (!failed) return;
      failed = false;
      say("Retrying…");
      if (sending.body) transmit();
      else rebase();
    }, "Retry");
  }
  function recovery(view) {
    displayKey = view.display;
    var info = view.recovery, screen = document.createElement("main");
    screen.id = "recovery";
    function add(tag, text) {
      var item = document.createElement(tag);
      item.textContent = text;
      screen.appendChild(item);
      return item;
    }
    var first = info.Reason === "first", lost = info.Reason === "lost";
    var heading = add("header", first ? "QUILLPERCH" : "QUILLPERCH   /   RECOVERY");
    if (typeof drawPet === "function") {
      var pet = document.createElement("span");
      pet.innerHTML = drawPet("cat", "focus");
      heading.appendChild(pet);
    }
    if (first) {
      add("h1", "Welcome");
      add("p", "Your work will be saved on this Kindle.");
      add("p", "Had a desk before? Exit and check your backup.");
      var start = add("button", "Start a new desk");
      start.style.marginBottom = "16px";
      start.onclick = function () {
        start.disabled = button.disabled = true;
        if (newer) newer.disabled = true;
        send("start", displayKey, "", function (code) {
          if (code === 204) start.textContent = "Opening your desk…";
          else {
            button.disabled = false;
            add("p", "Exit and open Quillperch again to check your desk.");
          }
        });
      };
    } else if (info.Reason === "both") {
      add("h1", "Two desk folders found");
      add("p", "There is a desk in pixel-data/desk and another in pixel-offline/desk. Neither was changed.");
      add("p", "Exit and back up both folders before choosing which desk to keep.");
    } else if (lost) {
      add("h1", "Your saved desk is missing");
      add("p", "Exit and check your storage or backup. Keep any desk folders you find.");
    } else if (info.Reason === "display") {
      add("h1", "Check sleep settings");
      add("p", "The previous session may have left the screen awake. This launch made no power changes.");
      add("p", "Exit, then restart your Kindle and open Quillperch again. A restart clears this. If the screen stayed awake, check the sleep setting first.").className = "next";
    } else if (info.Reason === "missing") {
      add("h1", "No desk folder found");
      add("p", "Nothing was created. Used this desk before? Exit and check storage. Keep any original files.");
      add("p", "On your Mac, open Quillperch → File. Choose Create Reader Copy from Backup, or Create Empty Reader Copy for a new desk. Both prepare separate folders.").className = "next";
    } else {
      add("h1", info.Generation ? "One copy is readable" : "Desk unavailable");
      add("p", info.Generation ?
        "Saved version " + info.Generation + " passed validation. It may be missing recent changes. The desk stayed closed." :
        "The desk folder is missing or could not be verified. No replacement desk was created.");
      add("p", info.Generation ?
        "Keep both files. Copy the whole desk folder to your Mac. In Quillperch, choose File → Recover Desk Folder to export a separate copy." :
        "Keep the original folder intact. Check the storage connection or use Restore as New Desk on your Mac with a verified backup.").className = "next";
    }
    if (view.previous) {
      var newer = add("button", "Use the newer version");
      newer.style.marginBottom = "16px";
      newer.onclick = function () {
        newer.disabled = button.disabled = true;
        if (start) start.disabled = true;
        send("newer", displayKey, "", function (code) {
          button.disabled = false;
          if (code === 204) newer.textContent = "Exit and open Quillperch again.";
          else {
            newer.disabled = false;
            say("Could not switch versions. Try again or copy the files again.");
          }
        });
      };
    }
    var button = add("button", first || lost || info.Reason === "both" ? "Exit" : "Exit desk");
    button.id = "recoveryExit";
    button.onclick = exit;
    document.body.appendChild(screen);
    say("");
  }
  function begin(code, view) {
    grant = null;
    if (code === 200 && view && view.recovery && view.display) {
      recovery(view);
      return;
    }
    if (code !== 200 || !view || !view.state || !view.token || !view.display || !view.revision || !view.prefix || !view.sequence) {
      say(helper ? "This page was closed or opened somewhere else. Open it again with: pixel open" :
        "Desk locked. Reopen from the original launcher. Your files are unchanged.");
      return;
    }
    version = view.revision;
    sequence = view.sequence;
    prefix = view.prefix;
    watched = !!view.watch;
    token = view.token;
    displayKey = view.display;
    tracked = JSON.stringify(view.state);
    draftNotice = view.draftNotice;
    repairNotice = !!view.repaired;
    lastDraft = JSON.stringify(view.pendingDrafts || {});
    Object.keys(view.pendingDrafts || {}).forEach(function (name) {
      var drafts = view.state.drafts || (view.state.drafts = {});
      drafts[name] = view.pendingDrafts[name];
    });
    window.readerDesk = {
      initial: view.state,
      delayDraft: delayDraft,
      flushDraft: flushDraft,
      delivery: !!view.delivery,
      // Store one picture. The desk itself only records its ID and name.
      addPicture: function (bytes, done) { send("asset", token, bytes, done); },
      // The years that left the desk: a list, or the days of one.
      archive: function (year, done) { send("archive", token, year, done); },
      readyForBackup: function () {
        return !!window.state && !unsaved() && !closing && !closed && !exitRequested;
      },
      stay: function () {
        if (!exitRequested) return;
        exitRequested = false;
        say("");
      },
      save: function (value, base) {
        if (closing) return;
        if (JSON.stringify(value) !== tracked) {
          if (window.readerDesk.trusted()) value.lastTrustedMs = window.readerDesk.trusted();
          // The note changed elsewhere while this one was being written.
          var old = JSON.parse(tracked), note;
          if (base) {
            var theirs = old.journal[base.day] || "";
            if (theirs !== base.text && value.journal[base.day] !== old.journal[base.day]) {
              note = {name: base.day, value: value.journal[base.day]};
              if (note.value === base.text) note.value = theirs;
              else joinNote(note, theirs);
              value.journal[base.day] = note.value;
            }
          }
          var snapshot = JSON.stringify(value);
          var ops = deskEdits(old,JSON.parse(snapshot));
          if (base) ops.forEach(function (op) {
            if (op.kind !== "PlanTomorrow") return;
            // “Use for tomorrow” carries no baseline for the new date.
            joinPlan(op, base.day === value.day ? base.tasks : null, old, base.seen, value);
            value.tomorrow.tasks = op.value.tasks.slice();
            snapshot = JSON.stringify(value);
          });
          if (note && note.cut) ops.forEach(function (op) {
            if (op.kind === "SaveNote" && op.name === note.name) op.cut = note.cut;
          });
          if (ops.length) queue.push({ops: ops, before: tracked});
          tracked = snapshot;
        }
        pump();
      }
    };
    deskGuard(window.readerDesk, exit);
    if (view.uptime) window.readerDesk.sample(view.uptime);
    window.readerDesk.resample = function (done) {
      send("clock", token, "", function (code, info) {
        done(code === 200 && info && typeof info.trusted === "boolean" &&
          typeof info.epoch === "number" ? info : null);
      });
    };
    document.body.setAttribute("data-epoch", String(view.epoch));
    document.body.setAttribute("data-offset", String(view.offset));
    window.addEventListener("beforeunload", function (event) {
      if (!closing && unsaved()) {
        event.preventDefault();
        event.returnValue = "";
      }
    });
    window.addEventListener("pageshow", function (event) {
      if (event.persisted && !unsaved()) location.reload();
    });
    if (view.delivery) document.body.setAttribute("data-delivery", "");
    peerPage = deskPeer(function (body, done) { flushDraft(); if (done) send("peer", token, body, done); },
      function () { return kept.length ? openKept : null; }, unsaved, view,
      function (body, done) { send("pair", token, body, done); });
    var script = document.createElement("script");
    script.src = "/desk.js";
    script.onerror = function () { say("Desk could not load. Reopen from the launcher."); };
    script.onload = function () {
      if (!window.state || !window.state.tasks) return;
      setupDaylight();
      var drafts = window.state.drafts || {};
      setupCaptures();
      setupConnectors(function (q, done) { send("connect", token, JSON.stringify(q), done); });
      ["card", "event", "quote", "solar"].forEach(function (key) {
        Object.keys(drafts[key] || {}).forEach(function (id) {
          document.getElementById(id).value = drafts[key][id];
        });
      });
      document.getElementById("edit").querySelector('[type="button"]').onclick = function () {
        if (window.state.drafts) delete window.state.drafts["task" + window.editing];
        window.show("edit", false);
        window.save();
        window.focusRow(window.editing);
      };
      document.addEventListener("input", captureDraft);
      document.addEventListener("focusout", flushDraft);
      document.addEventListener("submit", flushDraft, true);
      document.addEventListener("visibilitychange", function () { if (document.hidden) flushDraft(); });
      // It only shows while something is not saved. The banner says what to do.
      document.getElementById("connect").onclick = function () {};
      var display = document.getElementById("display");
      display.textContent = helper ? "Close desk" : "Exit desk";
      display.onclick = exit;
      frame.hidden = window.readerDesk.hasPrompt();
      say("");
      if (!sending && !failed) status("Saved here");
      // Only now is the opening notice gone, which covered the foot of the desk.
      window.illustratedTap.opened();
      ready = true;
      listen();
      askKept();
      window.setInterval(revive, 5000);
      document.addEventListener("visibilitychange", function () { if (!document.hidden) revive(); });
      window.readerDesk.agenda = deskAgenda(send, function () { return token; });
      if (view.delivery) savedRevision = deskDelivery(send, token, function () { return version; });
      if (view.watch) {
        var inFlight = false, resumePending = false, wakes = 0;
        var warning = "Display unavailable. Check sleep settings before reopening.";
        // Old engines reject a function declaration inside a strict block.
        var renew = function () {
          if (document.hidden || closing || inFlight) return;
          if (sleepReady) return;
          if (power.want() === "idle" && unsaved()) {
            flushDraft();
            var limit = setTimeout(function () { if (sleepReady) sleepReady(); }, 2000);
            sleepReady = function () {
              clearTimeout(limit);
              sleepReady = null;
              pulse();
            };
          } else pulse();
        };
        var pulse = function () {
          if (document.hidden || closing) return;
          inFlight = true;
          send("lease", displayKey, power.want(), function (code, info) {
            inFlight = false;
            if (closing) return;
            if (code === 204 && info) {
              power.show(info.battery);
              pull.battery(info.battery);
              if (wakes !== info.wake) {
                wakes = info.wake;
                power.touch();
                window.deskClockGap = true;
                revive();
                window.tick();
              }
              if (banner.textContent === warning) say("");
            } else if (!failed && (banner.hidden || telling)) say(warning);
            if (resumePending) { resumePending = false; renew(); }
          });
        };
        var power = deskPower(function () {
          if (inFlight) resumePending = true;
          else renew();
        });
        var pull = deskPull(function (value, done) { send("light", token, value, done); }, exit, function (done) { send("finger", token, "", done); });
        document.addEventListener("visibilitychange", renew);
        window.requestAnimationFrame(function () {
          window.requestAnimationFrame(function () {
            renew();
            window.setInterval(renew, 8000);
          });
        });
      }
    };
    document.head.appendChild(script);
  }
  say("Opening your desk…");
  send(grant ? "session" : "view", grant ? "open" : "view", grant, begin);
}());
