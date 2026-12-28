// Calendar events copied from the Mac. Read only, and never part of the desk.
// The last copy stays usable while the Mac is asleep.
function deskAgenda(send, token) {
  "use strict";
  var DAY = 86400, LIMIT = 12;
  var copy = null, raw = "", painted = null, all = false, asking = false;
  // The Mac's Kindle layout drops data-native-mac, so ask for its script.
  var onMac = !!window.deskLook || document.body.hasAttribute("data-native-mac");
  function clock() { return Math.floor(deskEpoch() / 1000); }
  function local(epoch) {
    var offset = copy && copy.offsets && copy.offsets[epoch];
    return new Date(Number.isInteger(offset) && Math.abs(offset) <= 50400 ? (epoch + offset) * 1000 : deskMillis(epoch)).toISOString().slice(0, 16);
  }
  // Whole days are dates. They must not shift with the device time zone.
  function date(epoch) { return new Date(epoch * 1000).toISOString().slice(0, 10); }
  function chosen() { return !!copy && copy.calendars.length > 0; }
  function stale() {
    var age = clock() - copy.asof;
    return age > DAY || age < -300;
  }
  // A calendar link can stop answering while the rest of the copy is new.
  function lapsed(calendar) { return !!calendar.read && clock() - Number(calendar.read) > DAY; }
  function since(calendar) { return "last read " + pretty(local(Number(calendar.read)).slice(0, 10)); }
  // A name can be 120 letters. One line has room for about 30.
  function brief(name) {
    name = screenText(name);
    return name.length > 30 ? name.slice(0, 29).replace(/[\uD800-\uDBFF]$/, "") + "…" : name;
  }
  function lapsedNow() { return chosen() && !stale() ? copy.calendars.filter(lapsed) : []; }
  function pretty(key) {
    var d = new Date(key + "T00:00:00Z");
    return "Sun Mon Tue Wed Thu Fri Sat".split(" ")[d.getUTCDay()] + " " + d.getUTCDate() + " " +
      "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split(" ")[d.getUTCMonth()];
  }
  function names() {
    var count = {}, out = {};
    copy.calendars.forEach(function (c) { count["n" + c.name] = (count["n" + c.name] || 0) + 1; });
    copy.calendars.forEach(function (c) {
      out["c" + c.id] = c.name + (count["n" + c.name] > 1 ? " · " + c.account : "");
    });
    return out;
  }
  // One row for each day an event touches, from today on.
  function rows() {
    var now = clock(), label = names(), list = [], keys = [], days = {}, n, over;
    lapsedNow().forEach(function (c) { label["c" + c.id] += " · " + since(c); });
    for (n = 0; n < 14; n++) keys.push(offset(n));
    copy.events.forEach(function (event) {
      var first, ends, from, until;
      over = !event.allDay && (event.end < now || (event.end === now && event.start < now));
      if (event.allDay) {
        first = date(event.start);
        ends = date(event.end - DAY);
      } else {
        from = local(event.start);
        until = local(event.end);
        first = from.slice(0, 10);
        ends = event.end > event.start ? local(event.end - 1).slice(0, 10) : first;
      }
      keys.forEach(function (key) {
        if (key < first || key > ends) return;
        var row = {day: key, order: "", when: "All day", note: "", title: event.title, id: event.calendar, also: event.also, event: event.allDay ? "" : event.id,
          calendar: label["c" + event.calendar]};
        // A long reminder that repeats daily overlaps itself. Once a day is enough.
        if (event.allDay) {
          var same = JSON.stringify([key, event.calendar, event.title]);
          if (days[same]) return;
          days[same] = true;
        }
        if (!event.allDay && (key === first || key === ends)) {
          if (key === first) {
            row.order = from.slice(11);
            row.when = timeText(row.order);
            if (key === ends && event.end > event.start) row.note = "to " + timeText(until.slice(11));
          } else {
            row.when = "Until " + timeText(until.slice(11));
          }
        }
        // Finished today. It stays in the list, so the day never looks empty.
        if (over) { row.note = "Ended"; row.over = true; }
        list.push(row);
      });
    });
    return list.sort(function (a, b) {
      var x = a.day + a.order + "\n" + a.title, y = b.day + b.order + "\n" + b.title;
      return x < y ? -1 : x > y ? 1 : 0;
    });
  }
  // The Mac shares calendars and may not read them now.
  // It says so once, so the age of that word does not matter.
  function off() { return !!copy && copy.off === true; }
  // A computer without the Mac app has only calendar links.
  var helper = document.body.hasAttribute("data-helper");
  function message(list) {
    if (helper && !chosen()) return "To see events here, open Connectors and add a calendar link.";
    if (off()) return "Calendar access is off, so your calendar events are not shown. " +
      (onMac ? "Open the Quillperch menu and choose Calendars…" : "On your Mac, open the Quillperch menu and choose Calendars…");
    if (!chosen()) return onMac ?
      "To see iCloud and Google events here, open the Quillperch menu and choose Calendars…" :
      "To see iCloud and Google events here, open Quillperch on your Mac and choose Calendars…";
    if (stale()) {
      var at = local(copy.asof);
      return "Last updated " + pretty(at.slice(0, 10)) + ", " + timeText(at.slice(11)) + ". " +
        (helper ? "Check Connectors." : onMac ? "Check Calendars… in the Quillperch menu." : "Open Quillperch on your Mac to update.");
    }
    var quiet = lapsedNow();
    if (quiet.length)
      return brief(quiet[0].name) + " was " + since(quiet[0]) + (quiet.length > 1 ? ", and " + (quiet.length - 1) + " more" : "") +
        ". Check Connectors on your Mac.";
    // A device keeps 300 events. Say where a full calendar was cut.
    var last = copy.events.length >= 300 && copy.events.reduce(function (at, event) { return Math.max(at, event.start); }, 0);
    if (last && local(last).slice(0, 10) < offset(13)) return "Events after " + pretty(local(last).slice(0, 10)) + " are not shown. Choose fewer calendars to see further ahead.";
    return list.length ? "" : "No events in the next 14 days.";
  }
  function make(tag, text, parent, className) {
    var x = document.createElement(tag);
    x.textContent = screenText(text);
    if (className) x.className = className;
    parent.appendChild(x);
    return x;
  }
  // Redraw only when something visible changed. E-ink updates are slow.
  function paint() {
    if (el("schedule").style.display !== "block") return;
    var list = chosen() ? rows() : [], text = message(list), today = day();
    // A few finished events give context, but only in room the rest leaves.
    var ended = list.filter(function (row) { return row.over; }).length;
    var skip = ended - Math.min(3, Math.max(0, LIMIT - list.length + ended));
    var shown = all ? list : list.filter(function (row) { return !row.over || skip-- <= 0; }).slice(0, LIMIT);
    var fresh = 0;
    while (fresh < shown.length && shown[fresh] === list[fresh]) fresh++;
    var next = JSON.stringify([text, today, list.length, shown]);
    if (next === painted) return;
    painted = next;
    put("agendaInfo", text);
    var box = el("agendaDays"), last = "";
    box.textContent = "";
    shown.forEach(function (row) {
      if (row.day !== last) {
        last = row.day;
        make("h2", (last === today ? "Today · " : last === offset(1) ? "Tomorrow · " : "") + pretty(last), box);
      }
      var line = make("div", "", box, "slot");
      var when = make("div", row.when, line, "when");
      if (row.note) make("small", row.note, when);
      make("small", row.calendar, make("div", row.title, line, "what"));
    });
    if (list.length > shown.length) {
      make("button", "Show all " + list.length, box).onclick = function () {
        all = true;
        paint();
        // The button is gone. Continue reading at the first new row.
        var row = box.querySelectorAll(".slot")[fresh];
        if (row) {
          row.tabIndex = -1;
          row.focus();
        }
      };
    }
  }
  // The earliest of the desk's own next event and the copied ones. Something
  // that lasts all of today comes after today's timed events.
  function next(own) {
    if (!chosen()) return own;
    var now = clock(), today = day(), best = own, aged = {};
    lapsedNow().forEach(function (c) { aged["c" + c.id] = true; });
    copy.events.forEach(function (event) {
      if (deskLeaves(event.calendar, event.title, event.also)) return;
      var time = event.allDay ? date(event.start) + "T00:00" : local(event.start);
      if (!event.allDay && (event.end < now || (event.end === now && event.start < now))) return;
      if (event.allDay ? time.slice(0, 10) < today : event.start < now - now % 60) return;
      if (event.allDay && time.slice(0, 10) === today) time = today + "T23:59";
      if (!best || time < best.time)
        best = {time: time, title: event.title, allDay: event.allDay, outside: true, stale: stale() || !!aged["c" + event.calendar]};
    });
    // The home line has room for about as much as a desk event may hold.
    if (best && best.outside && best.title.length > 60)
      best.title = best.title.slice(0, 59).replace(/[\uD800-\uDBFF]$/, "") + "…";
    return best;
  }
  function dayBefore(key) { return new Date(Date.parse(key + "T00:00:00Z") - 86400000).toISOString().slice(0, 10); }
  // Rows for the desk itself. Finished events stay on the calendar page.
  function upcoming(every) {
    // Something that lasts for days, or comes back every day, takes one row.
    var seen = {}, last = {};
    return chosen() ? rows().filter(function (row) {
      var same = "k" + (row.event || JSON.stringify([row.id, row.title]));
      if (row.over || !every && deskLeaves(row.id, row.title, row.also)) return false;
      var known = row.event ? seen[same] : last[same] === row.day || last[same] === dayBefore(row.day);
      last[same] = row.day;
      seen[same] = true;
      return !known;
    }) : [];
  }
  var revoked = false, generation = 0, retry = null, late = null, again = false, delay = 500, pending = false;
  function replace(data) {
    var text = JSON.stringify(data);
    if (text === raw) return;
    raw = text;
    if (chosen() && (!data || !data.calendars.length || !sameRows(data))) {
      // A closed schedule or a clock prompt can prevent an ordinary repaint.
      el("agendaDays").textContent = "";
      painted = null;
      ["deskPick", "soonList"].forEach(function (id) {
        if (!el(id)) return;
        el(id).textContent = "";
        el(id).removeAttribute("data-key");
      });
      if (el("agenda")) {
        put("agenda", "Calendar");
        el("agenda").removeAttribute("title");
      }
    }
    copy = data;
    tick();
  }
  // When a link was read changes every five minutes. The pages repaint by
  // themselves when the words about it change.
  function unread(key, value) { return key === "read" ? undefined : value; }
  function sameRows(data) {
    return JSON.stringify(copy.calendars, unread) === JSON.stringify(data.calendars, unread) &&
      JSON.stringify(copy.events) === JSON.stringify(data.events);
  }
  function revoke() {
    revoked = true;
    clearTimeout(retry);
    clearTimeout(late);
    replace(null);
  }
  function refresh(changed) {
    if (revoked) return;
    if (changed) {
      // This may be a withdrawal, so an answer already on its way is too old.
      // Drop the shown copy unless the new one is here soon. Dropping it at
      // once would flash the reader's screen each time the Mac sends news.
      generation++;
      pending = true;
      delay = 500;
      again = false;
      clearTimeout(retry);
      retry = null;
      clearTimeout(late);
      late = setTimeout(function () { if (pending) replace(null); }, 2000);
    } else if (retry !== null) return;
    else if (asking) { again = true; return; }
    var mine = generation;
    asking = true;
    send("agenda", token(), "", function (code, data) {
      if (revoked || mine !== generation) return;
      asking = false;
      if (code === 403 || code === 401) return revoke();
      if (code === 204) replace(null);
      else if (code === 200 && data && Array.isArray(data.events) && Array.isArray(data.calendars)) replace(data);
      else {
        if (pending) {
          replace(null);
          retry = setTimeout(function () {
            if (mine !== generation) return;
            retry = null;
            refresh();
          }, delay);
          delay = Math.min(30000, delay * 2);
        }
        return;
      }
      pending = false;
      if (again) { again = false; refresh(); }
    });
  }
  // The desk calls refresh as soon as a new copy arrives. This is a fallback.
  setInterval(function () { if (!document.hidden) refresh(); }, 60000);
  document.addEventListener("visibilitychange", function () { if (!document.hidden) refresh(); }, false);
  refresh();
  return {
    revoke: revoke,
    refresh: refresh,
    upcoming: upcoming,
    off: off,
    old: function () {
      if (off()) return "Calendar access is off";
      if (chosen() && stale()) return "Calendar last updated " + pretty(local(copy.asof).slice(0, 10));
      var quiet = lapsedNow().filter(function (c) { return !calendarsHidden(c.id); })[0];
      return quiet ? brief(quiet.name) + " " + since(quiet) : "";
    },
    calendars: function () { return chosen() ? copy.calendars : []; },
    next: next,
    paint: paint,
    chosen: chosen,
    open: function () {
      all = false;
      painted = null;
      paint();
      refresh();
    }
  };
}
