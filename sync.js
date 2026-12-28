// Read-only Mac observations stay in memory. No remote value enters state.end.
var clockDelta = 0,
  connected = false,
  generation = 0,
  alarm = null,
  lastTimerCheck = null,
  busy = null,
  lastRows = "",
  checked = false;
function requestDesk(path, body, cb) {
  var req = new XMLHttpRequest(),
    ticket = generation,
    finished = false;
  function finish(status, data) {
    if (ticket !== generation || finished) return;
    finished = true;
    cb(status, data);
  }
  req.open(body === null ? "GET" : "POST", "/" + path, true);
  req.timeout = 10500;
  req.setRequestHeader("X-Desk", "1");
  req.onload = function () {
    var data;
    try {
      data = JSON.parse(req.responseText);
    } catch (e) {
      return finish(0, null);
    }
    finish(req.status, data);
  };
  req.onerror = req.ontimeout = function () {
    finish(0, null);
  };
  req.send(body);
}
function epochValid(n) {
  return Number.isInteger(n) && n >= 0 && n < 253402300800;
}
function deskMillis(epoch) {
  var offset = busy && busy.offsets && busy.offsets[epoch];
  var shift = Number.isInteger(offset) && Math.abs(offset) <= 50400
    ? offset * 1000
    : window.readerDesk ? window.readerDesk.shift(epoch * 1000) : utcShift;
  return epoch * 1000 + shift;
}
function deskTime(epoch) {
  var t = new Date(deskMillis(epoch)).toISOString();
  return (
    (t.slice(0, 10) === day() ? "" : t.slice(5, 10) + " ") + timeText(t.slice(11, 16))
  );
}
function staleTimer(age) {
  return age < -5 || age >= 40;
}
// The regular display tick may be five seconds away when a feed expires.
// Recheck the current reading once at its deadline, including after clock sync.
var mirrorExpiry, mirrorDeadline;
function scheduleMirrorExpiry() {
  var deadline = null;
  if (connected && alarm && alarm.status === "running") {
    var end = (alarm.asof + Math.min(40, alarm.remaining)) * 1000 - clockDelta;
    if (end > Date.now() && end - Date.now() <= 45000) deadline = end;
  }
  // Manual mode has no polling. Empty a snapshot at its actual boundary
  // and downgrade a live source as soon as its last check becomes stale.
  if (connected && busy && busy.status !== "unavailable") {
    var limits = [busy.until, busy.checked + 361];
    if (busy.status === "ok") limits.push(busy.asof + 361);
    limits.forEach(function (value) {
      if (!epochValid(value)) return;
      var at = value * 1000 - clockDelta;
      if (at > Date.now() && at - Date.now() <= 180005000 &&
          (deadline === null || at < deadline)) deadline = at;
    });
  }
  if (deadline === mirrorDeadline) return;
  clearTimeout(mirrorExpiry);
  mirrorDeadline = deadline;
  if (deadline !== null) {
    mirrorExpiry = setTimeout(function () {
      if (mirrorDeadline !== deadline) return;
      mirrorDeadline = null;
      tick();
    }, Math.max(0, deadline - Date.now()));
  }
}
function readMirror() {
  if (!connected || !alarm || alarm.status !== "running") return null;
  var age = Math.floor((Date.now() + clockDelta) / 1000) - alarm.asof;
  if (staleTimer(age) || alarm.remaining <= age) return null;
  return { kind: alarm.kind, minutes: Math.ceil((alarm.remaining - age) / 60) };
}
function showFeeds(event, remote, manualLabel) {
  var agendaLabel = manualLabel;
  var epoch = Math.floor((Date.now() + clockDelta) / 1000),
    live = false,
    mode = "",
    label = "Pair Mac";
  var detail = "", cal = "Mac disconnected",
    slots = [],
    timer = "Shared timer unavailable";
  var taken = false;
  if (connected) {
    label = "Mac linked";
    if (alarm && alarm.status !== "unavailable") {
      var age = epoch - alarm.asof;
      var left = alarm.remaining - age;
      if (staleTimer(age)) {
        timer = "Kitestring stale";
        label = "Mac stale";
      } else if (remote) {
        mode = alarm.kind;
        label = "Kite · " + Math.ceil(left / 60) + "m";
        timer = "Kitestring · " + mode + " · " + Math.ceil(left / 60) + " min";
      } else
        timer =
          alarm.status === "idle"
            ? "Kitestring · no armed timer"
            : "Checking Kitestring";
    }
    if (lastTimerCheck !== null)
      timer += " · Checked " + deskTime(lastTimerCheck);
    cal = "Calendar unavailable";
    if (busy && busy.status !== "unavailable") {
      var old =
        epoch - busy.checked > 360 ||
        epoch < busy.checked - 5 ||
        (busy.status === "ok" &&
          (epoch - busy.asof > 360 || epoch < busy.asof - 5));
      var snap = busy.status === "snapshot";
      var covered = epochValid(busy.until) && busy.until > busy.asof;
      var expired = covered && busy.until <= epoch;
      var unknown = !covered || epoch < busy.asof - 5;
      if (!expired && !(snap && unknown)) {
        busy.intervals.forEach(function (row) {
          var end = covered ? Math.min(row[1], busy.until) : row[1];
          if (end > epoch && end > row[0]) slots.push([row[0], end]);
        });
      }
      live = !old && !snap;
      var source = busy.source + (snap ? " snapshot" : "");
      if (expired) {
        cal = snap ? "Calendar snapshot expired" : "Calendar coverage expired";
        detail = source + " · Coverage expired at " + deskTime(busy.until) +
          (window.readerDesk ? ". Check sync under Saved here." : ". Refresh to check again.");
      } else {
        cal = (old ? "Stale · " : "") + source + " · " + deskTime(busy.asof);
        detail = (old ? "Stale · " : "") + source +
          " · Checked " + deskTime(busy.checked) + " · " +
          (unknown ? "Coverage unknown" : "Until " + deskTime(busy.until));
        if (snap) detail += " · Saved " + deskTime(busy.asof);
        if (!slots.length) {
          if (old || unknown) cal = old ? "Stale · Calendar unavailable" : "Calendar unavailable";
          else {
            var empty = live ? "No busy times" : "No upcoming times saved";
            cal = empty + " · Until " + deskTime(busy.until);
            detail += " · " + empty;
          }
        }
      }
      if (old || expired) label = mode ? label : "Mac stale";
    }
    if (!alarm) label = busy ? "Timer offline" : "Mac offline";
    var next = slots[0];
    var manual = event ? Date.parse(event.time + ":00Z") : Infinity;
    // A calendar title says more than the busy time it caused.
    if (event && event.outside) manual--;
    if (next && (next[0] <= epoch || deskMillis(next[0]) <= manual)) {
      taken = true;
      agendaLabel =
        (live ? "" : old ? "Stale · " : "Saved · ") +
        "Busy " +
        deskTime(next[0]) +
        "–" +
        deskTime(next[1]);
    } else if (!event) {
      agendaLabel = cal;
    }
  }
  var shared = window.readerDesk && window.readerDesk.agenda;
  if (shared && shared.off() && !event) agendaLabel = "Calendar access is off";
  // The list of next events leaves busy times out, so the Mac keeps this
  // button on screen when it holds one.
  if (taken) el("agenda").setAttribute("data-busy", "");
  else el("agenda").removeAttribute("data-busy");
  if (el("agenda").textContent !== agendaLabel) {
    if (agendaLabel.length > 40) el("agenda").setAttribute("data-long", "");
    else el("agenda").removeAttribute("data-long");
    put("agenda", agendaLabel);
  }
  if (!window.readerDesk) put("connect", label);
  put("timerInfo", timer);
  var copied = window.readerDesk && window.readerDesk.agenda && window.readerDesk.agenda.chosen();
  if (!detail && copied) detail = "Events from your Mac calendars are on the Calendar page.";
  if (!detail && window.readerDesk) {
    detail = "Calendar unavailable · " +
      (!window.readerDesk.delivery ? "Only events added on this device appear here." :
       window.readerDesk.syncMode === "paused" ? "Sync is paused. Open Saved here to resume." :
       "Check Calendar sharing on the paired Mac, then sync again.");
  }
  put("calendarInfo", detail || cal);
  // Copied events need no apology for a missing busy feed.
  put("busyInfo", !(connected && busy) && copied ? "" : detail || cal);
  var summary = slots
    .map(function (r) {
      return deskTime(r[0]) + " – " + deskTime(r[1]);
    })
    .join("\n");
  if (summary !== lastRows) {
    lastRows = summary;
    put("busySlots", summary);
  }
  return mode;
}
function statusPanel(msg) {
  put(
    "linkStatus",
    msg ||
      (connected ? "Paired with this Mac" : "Use a one-time pairing code."),
  );
  if (state.disconnectPending && !msg)
    put(
      "linkStatus",
      "Disconnect pending. Reconnect to Wi-Fi or revoke on the Mac.",
    );
  show("pairForm", !connected && !state.disconnectPending);
  show("linked", connected);
}
function connections() {
  page("links");
  statusPanel();
}
function finishDisconnect() {
  if (disconnecting) return;
  disconnecting = true;
  requestDesk("forget", "", function (code) {
    disconnecting = false;
    if (code === 200) {
      delete state.disconnectPending;
      save();
      statusPanel("Disconnected");
    } else
      statusPanel("Offline. Disconnect pending. Revoke on the Mac if needed.");
  });
}
var disconnecting = false;
function clearSources() {
  if (connected) generation++;
  connected = false;
  lastTimerCheck = alarm = busy = null;
}
function forgetMac() {
  clearSources();
  tick();
  state.disconnectPending = true;
  save();
  statusPanel("Disconnecting…");
  finishDisconnect();
}
function timerPoll(first) {
  if (state.disconnectPending) return;
  if (!connected && !first) return;
  requestDesk("timer", null, function (code, data) {
    checked = code === 200 || code === 401 || code === 403;
    if (code === 401 || code === 403) {
      clearSources();
      statusPanel("Pair this reader to see Mac sources.");
    } else if (
      code === 200 &&
      data &&
      epochValid(data.asof) &&
      Number.isInteger(data.remaining) &&
      data.remaining >= 0 &&
      data.remaining <= 172800 &&
      ["idle", "running", "unavailable"].indexOf(data.status) >= 0 &&
      ["focus", "break"].indexOf(data.kind) >= 0
    ) {
      alarm = data;
      lastTimerCheck = data.asof;
      if (!connected) {
        connected = true;
        statusPanel();
      }
    } else alarm = null;
    tick();
  });
}
function calendarPoll() {
  requestDesk("busy", null, function (code, v) {
    if (code === 401 || code === 403) {
      checked = true;
      clearSources();
      statusPanel();
    } else if (
      code === 200 &&
      v &&
      epochValid(v.checked) &&
      Array.isArray(v.intervals) &&
      v.intervals.every(function (r) {
        return (
          Array.isArray(r) &&
          r.length === 2 &&
          epochValid(r[0]) &&
          epochValid(r[1]) &&
          r[0] < r[1] &&
          r[1] < 253402300800
        );
      }) &&
      (v.until === undefined || (epochValid(v.until) && v.until > v.asof)) &&
      (v.status === "unavailable" ||
        (epochValid(v.asof) &&
          (v.status === "ok" ||
            (v.status === "snapshot" && epochValid(v.until)))))
    ) {
      busy = v;
      if (!connected) {
        connected = true;
        statusPanel();
      }
    } else busy = null;
    tick();
  });
}
function refreshFeeds() {
  if (state.disconnectPending) {
    finishDisconnect();
    return;
  }
  generation++;
  requestDesk("clock", null, function (code, data) {
    if (
      code === 200 &&
      data &&
      typeof data.offset === "number" &&
      Math.abs(data.offset) <= 50400
    ) {
      if (
        typeof data.epoch === "number" &&
        Math.abs(data.epoch * 1000 - Date.now()) < 3600000
      )
        clockDelta = data.epoch * 1000 - Date.now();
      utcShift = data.offset * 1000;
      tick();
    }
  });
  timerPoll(true);
  calendarPoll();
}
function initFeeds() {
  el("pairForm").onsubmit = function (e) {
    e.preventDefault();
    generation++;
    var code = el("pairCode").value;
    el("pairCode").value = "";
    statusPanel("Checking code…");
    requestDesk("pair", code, function (status) {
      if (status === 200) {
        connected = true;
        checked = true;
        statusPanel();
        refreshFeeds();
      } else
        statusPanel(
          status === 403
            ? "Code rejected or expired. Get a new code on the Mac."
            : "Connection failed. Check Wi-Fi.",
        );
    });
  };
  refreshFeeds();
  setInterval(function () {
    if (!document.hidden) timerPoll(!checked);
  }, 15000);
  setInterval(function () {
    if (!document.hidden) refreshFeeds();
  }, 240000);
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden) {
      tick();
      refreshFeeds();
    }
  });
  window.addEventListener("online", refreshFeeds);
  window.addEventListener("pageshow", function (e) {
    if (e.persisted) refreshFeeds();
  });
}
