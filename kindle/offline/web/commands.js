// Keep wire counters as decimal strings even beyond Number.MAX_SAFE_INTEGER.
function nextCounter(value) {
  var chars = value.split(""), i = chars.length - 1;
  while (i >= 0 && chars[i] === "9") { chars[i] = "0"; i--; }
  if (i < 0) chars.unshift("1");
  else chars[i] = String(Number(chars[i]) + 1);
  return chars.join("");
}

// What a desk becomes on a later day. The desk itself stays as it is.
function turnedDay(desk, date) {
  return turnDay({day: desk.day, tasks: desk.tasks, done: desk.done, tomorrow: desk.tomorrow, captures: desk.captures, journal: desk.journal,
    step0: desk.step0, step1: desk.step1, step2: desk.step2, step3: desk.step3}, date);
}

// Translate one UI transaction into explicit operations. Never send the
// snapshot, personal history, or a toggle that could invert on replay.
function deskEdits(old, data) {
  var ops = [], tasks = old.tasks, done = old.done, plan = old.tomorrow, parked = old.captures, start = old;
  function changed(a,b) { return JSON.stringify(a) !== JSON.stringify(b); }
  function named(kind,name,value) { ops.push({kind:kind,name:name,value:value}); }
  if (data.day !== old.day) {
    ops.push({kind:"NextDay",value:data.day});
    var turned = start = turnedDay(old, data.day);
    tasks = turned.tasks;
    done = [];
    plan = turned.tomorrow;
    parked = turned.captures;
  }
  if (data.restartDay && data.restartDay !== old.restartDay)
    ops.push({kind:"RestartShown",value:data.restartDay});
  data.tasks.forEach(function (v,i) {
    var step = data["step" + i], next = step && changed(start["step" + i], step) &&
      {kind:"SetNext",day:data.day,index:i,task:step.task,value:step.text};
    // A step goes with its words, whichever were written first.
    if (next && step.task !== v) ops.push(next);
    if (tasks[i] !== v) ops.push({kind:"SetPriority",day:data.day,index:i,value:v});
    if (typeof data.done[i] === "boolean" && data.done[i] !== done[i])
      ops.push({kind:"SetDone",day:data.day,index:i,value:data.done[i]});
    if (next && step.task === v) ops.push(next);
  });
  ["pet","theme","format","face","fixed","rotation","quote","quoteStep","pixelDefaultApplied","awake","view","nowIndex","wallpaper","quotePick","slot","dial","digits","hide"].forEach(function (name) {
    if (data[name] !== old[name]) named("SetPreference",name,data[name]);
  });
  // Both lists hold rows with permanent IDs. Rows are never edited in place.
  function rows(key,noun) {
    var before = old[key] || [], after = data[key] || [];
    function has(list,id) { return list.some(function (row) { return row.id === id; }); }
    before.forEach(function (row) { if (!has(after,row.id)) ops.push({kind:"Remove" + noun,name:row.id}); });
    after.forEach(function (row) { if (!has(before,row.id)) ops.push({kind:"Add" + noun,value:row}); });
  }
  rows("wallpapers","Wallpaper");
  rows("myQuotes","Quote");
  if (changed(parked, data.captures)) {
    var seen = {};
    (parked || []).forEach(function (row) { seen[row.id] = row; });
    (data.captures || []).forEach(function (row) {
      if (!seen[row.id]) ops.push({kind:"AddCapture",value:row});
      else if (row.done && !seen[row.id].done) ops.push({kind:"DoneCapture",name:row.id});
    });
  }
  if (changed(old.solar,data.solar)) named("SetPreference","solar",data.solar || []);
  if (changed(plan,data.tomorrow)) ops.push({kind:"PlanTomorrow",value:data.tomorrow});
  function entries(key,kind) {
    var before = (key === "journal" ? start : old)[key] || {}, after = data[key] || {};
    Object.keys(after).forEach(function (id) {
      if (key === "drafts" && (id === "quote" || id === "solar")) return;
      if (changed(before[id],after[id])) named(kind,id,after[id]);
    });
  }
  entries("drafts","SaveDraft");
  entries("journal","SaveNote");
  entries("reviews","GradeCard");
  Object.keys(old.drafts || {}).forEach(function (id) {
    if (id === "quote" || id === "solar") return;
    if (!data.drafts || !data.drafts[id]) ops.push({kind:"DiscardDraft",name:id});
  });
  for (var i = old.extra.length; i < data.extra.length; i++)
    ops.push({kind:"AddCard",index:i,value:data.extra[i]});
  if (changed(old.events,data.events)) {
    if (old.events.length && !old.events[0].id) {
      ops.push({kind:"IdentifyEvents"});
      identifyEvents(old.events);
    }
    var j = 0, end = old.events.length, last = data.events.length;
    while (j < end && j < last && !changed(old.events[j],data.events[j])) j++;
    while (end > j && last > j && !changed(old.events[end-1],data.events[last-1])) { end--; last--; }
    while (end > j) {
      end--;
      ops.push({kind:"RemoveEvent",index:end,value:old.events[end]});
    }
    for (; j < last; j++) ops.push({kind:"AddEvent",index:j,value:data.events[j]});
  }
  if (!!data.clockHold !== !!old.clockHold) ops.push({kind:"HoldClock",value:!!data.clockHold});
  if (old.end && !data.end && !data.left && data.lastTrustedMs < old.end)
    data.lastTrustedMs = old.end;
  if (data.lastTrustedMs !== old.lastTrustedMs)
    ops.push({kind:"SampleClock",value:data.lastTrustedMs});
  if (["end","duration","left","rest","localSelected"].some(function (name) { return data[name] !== old[name]; }) || changed(old.follow,data.follow)) {
    var kind = data.end ? "Start" : !data.left ? "Finish" :
      old.end && (data.left < data.duration*60 ||
        old.follow && data.follow && old.follow.id === data.follow.id) ? "Pause" : "Reset";
    var day = "";
    if (kind === "Finish" && !data.rest) {
      Object.keys(data.history).forEach(function (key) {
        if (old.history[key] !== data.history[key]) day = key;
      });
    }
    ops.push({kind:kind,day:day,end:data.end || 0,left:data.left,duration:data.duration,
      rest:!!data.rest,localSelected:!!data.localSelected});
  }
  return ops;
}

// Two notes for one day keep both texts. Null means that together they are too
// long.
function bothNotes(theirs, mine) {
  if (!theirs || mine.indexOf(theirs) >= 0) return mine;
  if (!mine || theirs.indexOf(mine) >= 0) return theirs;
  return (theirs + "\n\n" + mine).length <= 1500 ? theirs + "\n\n" + mine : null;
}

// Save a note over one that somebody else wrote. If both do not fit, the newer
// one stays whole and the other is cut short. Its whole text goes in "cut", to
// be kept beside the desk before the note is sent.
function joinNote(op, theirs) {
  var both = bothNotes(theirs, op.value), room = 1500 - op.value.length - 3;
  if (both === null) {
    op.cut = theirs;
    // Never end in the middle of a character.
    theirs = theirs.slice(0, Math.max(0, room)).replace(/[\uD800-\uDBFF]$/, "");
    both = theirs ? theirs + "\u2026\n\n" + op.value : op.value;
  }
  op.value = both;
}

// A refreshed priority wins unless the writer edited that field again after
// seeing the refresh. Keep displaced words before discarding the draft.
function joinPlan(op, before, desk, seen, page) {
  var plan = desk.tomorrow && desk.tomorrow.date === op.value.date ? desk.tomorrow : null;
  // Ticked work is no suggestion for tomorrow.
  var current = plan ? plan.tasks : desk.tasks.map(function (task, i) {
    return (desk.done || [])[i] || page && (page.done || [])[i] && page.tasks[i] === task ? "" : task;
  });
  op.value.tasks = op.value.tasks.map(function (mine, i) {
    var theirs = current[i];
    if (before && mine === before[i] && (!seen || seen[i] === before[i])) return theirs;
    // Today supplies defaults only. A missing baseline means a legacy draft.
    if (!plan || mine === theirs || (before && theirs === before[i])) return mine;
    var newer = !before || (seen && seen[i] === theirs), left = newer ? theirs : mine;
    if (left) {
      if (!op.cuts) op.cuts = [];
      op.cuts.push({kind:"priority",day:op.value.date,text:left});
    }
    return newer ? mine : theirs;
  });
}

// Fit one saved-up edit to a desk that changed elsewhere. "old" is the desk the
// edit was made on and "desk" is the newest one. Returns the operations to
// send, an empty list when nothing is left to do, or null when text would be
// lost and the person has to look.
// The page supplies its current typing and gets back any thought that did not fit.
function rebaseEdits(ops, old, desk, park) {
  var typing = park && park.typing;
  var result = [], today = desk.day, end = desk.end || 0, fits = true;
  var events = (desk.events || []).slice(), extra = (desk.extra || []).slice();
  var mine = (old.extra || []).slice(), i, fullThought;
  var captures = desk.captures || [], draft = (old.drafts || {}).park, saved = (desk.drafts || {}).park;
  function removing(kind, id) {
    return ops.some(function (op) { return op.kind === kind && op.name === id; });
  }
  function taskAt(state, day, index) {
    return (state.day < day ? turnedDay(state, day) : state).tasks[index];
  }
  function same(a, b) { return JSON.stringify(a) === JSON.stringify(b); }
  function find(list, id) {
    for (var n = 0; n < list.length; n++) if (list[n].id === id) return n;
    return -1;
  }
  // A review names its card by position. Repeated cards match in order.
  function card(name) {
    var at = Number(name) - 7, copies = 0, n;
    if (at < 0) return name;
    var sources = Object.keys(old.cardSources || {});
    for (n = 0; n < sources.length; n++) {
      if (old.cardSources[sources[n]] === at && desk.cardSources && desk.cardSources[sources[n]] != null)
        return String(7 + desk.cardSources[sources[n]]);
    }
    for (n = 0; n < at; n++) if (same(mine[n], mine[at])) copies++;
    for (n = 0; n < extra.length; n++) {
      if (same(extra[n], mine[at]) && copies-- === 0) return String(7 + n);
    }
    return null;
  }
  function event(row) { return {id: row.id, time: row.time, title: row.title}; }
  // A complete copy into a new, unticked priority can be retried from
  // the open thought. Keep a separately typed title for conflict review.
  if (ops.length === 3 && ops[0].kind === "SetPriority" && ops[1].kind === "SetDone" &&
      !ops[1].value && ops[1].index === ops[0].index && ops[2].kind === "DoneCapture" &&
      taskAt(desk, today, ops[0].index) && captures.some(function (row) {
        return !row.done && row.id === ops[2].name && row.text === ops[0].value;
      })) return [];
  events = events.map(event);
  ops.forEach(function (op) {
    var copy = JSON.parse(JSON.stringify(op)), at, name;
    switch (op.kind) {
      case "NextDay":
        if (today >= op.value) return;
        today = op.value;
        break;
      case "RestartShown":
        if (op.value !== today || desk.restartDay === today) return;
        break;
      case "SetNext":
        name = "step" + op.index;
        if (op.day !== today || op.task !== taskAt(desk, today, op.index) ||
            !same(old[name], desk[name])) fits = false;
        break;
      case "AddCapture":
        at = find(captures, op.value.id);
        if (at >= 0 && captures[at].text === op.value.text) return;
        if (captures.length >= 100 && !captures.some(function (row) { return row.done; })) {
          if (fullThought) return appendThought(op.value.text);
          if (saved && !same(saved, draft) && (saved.text !== op.value.text || saved.next)) fits = false;
          copy = {kind:"SaveDraft",name:"park",value:{text:op.value.text}};
          if (draft && draft.text.trim() === op.value.text) copy.value.text = draft.text;
          fullThought = copy.value;
        } else if (at >= 0) copy.value.id = newEventID(captures);
        break;
      case "DoneCapture":
        at = find(captures, op.name);
        i = find(old.captures || [], op.name);
        if (at >= 0 && (i < 0 || captures[at].text !== old.captures[i].text)) fits = false;
        else if (at < 0 || captures[at].done) {
          if (ops.some(function (edit) { return edit.kind === "SetPriority" || edit.kind === "PlanTomorrow"; })) fits = false;
          return;
        }
        break;
      case "SetPriority": case "SetDone":
        if (op.kind === "SetPriority" && !taskAt(old, today, op.index) && taskAt(desk, today, op.index) &&
            taskAt(desk, today, op.index) !== op.value) fits = false;
        if (op.day !== today) {
          if (op.kind === "SetPriority" && op.value) fits = false;
          return;
        }
        if (op.kind === "SetPriority" && taskAt(desk,today,op.index) &&
            taskAt(old,today,op.index) !== taskAt(desk,today,op.index) &&
            op.value !== taskAt(desk,today,op.index)) {
          copy.cuts = [{kind:"priority",day:today,text:taskAt(desk,today,op.index)}];
        }
        if (op.kind === "SetDone" && taskAt(old, today, op.index) !== taskAt(desk, today, op.index) &&
            !result.some(function (edit) {
              return edit.kind === "SetPriority" && edit.day === today && edit.index === op.index;
            })) fits = false;
        break;
      case "SetPreference":
        if (op.name === "wallpaper" && !op.value && removing("RemoveWallpaper", old.wallpaper) &&
            desk.wallpaper !== old.wallpaper) return;
        if ((op.name === "quotePick" && !op.value || op.name === "quote" && op.value === "mix") &&
            removing("RemoveQuote", old.quotePick) &&
            (desk.quotePick !== old.quotePick || op.name === "quote" && desk.quote !== "pick")) return;
        break;
      case "PlanTomorrow":
        if (op.value.date <= today) { fits = false; return; }
        if (ops.some(function (edit) { return edit.kind === "DoneCapture"; })) {
          if (!same(old.tomorrow, desk.tomorrow)) fits = false;
        } else joinPlan(copy, (old.tomorrow || old).tasks, desk, null, old);
        break;
      case "SaveNote":
        name = (desk.journal || {})[op.name];
        if (name !== (old.journal || {})[op.name]) joinNote(copy, name);
        break;
      case "SaveDraft":
        if (fullThought && op.name === "park") {
          if (!park || !park.queue) typing = typing || op.value;
          return;
        }
        if (op.name === "park" && saved && !same(saved, draft) && !same(saved, op.value)) fits = false;
        break;
      case "DiscardDraft":
        if (fullThought && op.name === "park") return;
        if (!desk.drafts || !desk.drafts[op.name]) return;
        if (op.name === "park" && !same(saved, draft)) fits = false;
        break;
      case "AddCard":
        copy.index = extra.length;
        extra.push(op.value);
        mine.push(op.value);
        break;
      case "GradeCard":
        copy.name = card(op.name);
        if (copy.name === null) return;
        break;
      case "IdentifyEvents":
        if (!events.length || events[0].id) return;
        events.forEach(function (row, n) { row.id = "legacy-" + n; });
        break;
      case "RemoveEvent":
        at = find(events, op.value.id);
        if (at < 0) return;
        copy.index = at;
        copy.value = events[at];
        events.splice(at, 1);
        break;
      case "AddEvent":
        if (find(events, op.value.id) >= 0) return;
        copy.index = Math.min(op.index, events.length);
        events.splice(copy.index, 0, event(op.value));
        break;
      case "AddWallpaper": case "AddQuote":
        if (find(desk[op.kind === "AddQuote" ? "myQuotes" : "wallpapers"] || [], op.value.id) >= 0) return;
        break;
      case "RemoveWallpaper": case "RemoveQuote":
        if (find(desk[op.kind === "RemoveQuote" ? "myQuotes" : "wallpapers"] || [], op.name) < 0) return;
        break;
      case "HoldClock":
        if (!op.value && !desk.clockHold) return;
        break;
      case "Reset":
        if (old.keepGoing && !desk.keepGoing) return;
        if (op.duration === 5 && !op.rest && !old.end && end) return;
        break;
      case "Start":
        // Someone already changed the timer on the other device.
        if (end || op.left !== desk.left || op.duration !== desk.duration || op.rest !== !!desk.rest) return;
        break;
      case "Pause": case "Finish":
        if (end !== (old.end || 0)) return;
        break;
    }
    result.push(copy);
  });
  // Fold submitted thoughts in order, then the words still in the box.
  // Leave the queue intact for review if either draft field would overflow.
  function appendThought(text) {
    if (!text) return;
    var key = fullThought.next ? "next" : "text";
    var joined = fullThought[key] + " " + text;
    if (joined.length <= 280) fullThought[key] = joined;
    else if (key === "text") fullThought.next = text;
    else fits = false;
  }
  if (fullThought) {
    if (park && park.queue) park.queue.forEach(function (item) {
      item.ops.forEach(function (edit) {
        if (edit.kind === "AddCapture") appendThought(edit.value.text);
      });
    });
    if (typing) {
      appendThought(typing.text);
      appendThought(typing.next);
    }
  }
  if (!fits) return null;
  if (park) park.returned = fullThought;
  // A naming step is only valid right before an event edit.
  for (i = result.length - 1; i >= 0; i--) {
    if (result[i].kind === "IdentifyEvents" && (!result[i + 1] || !/Event$/.test(result[i + 1].kind))) result.splice(i, 1);
  }
  // A clock sample alone is not an edit.
  return result.some(function (op) { return op.kind !== "SampleClock"; }) ? result : [];
}

// Conflict review stays local. Render only the edits, never cookies, command
// identifiers or diagnostics. A stale tab cannot retry over a newer writer.
function reviewDeskEdits(batches, discard) {
  interruptWelcome();
  var screen = document.createElement("section");
  screen.id = "editConflict";
  screen.setAttribute("role","dialog");
  screen.setAttribute("aria-modal","true");
  screen.setAttribute("aria-label","Unsaved changes");
  function item(tag, text) {
    var node = document.createElement(tag);
    node.textContent = screenText(text);
    screen.appendChild(node);
    return node;
  }
  function button(text, run) {
    var b = item("button",text);
    b.onclick = run;
    return b;
  }
  function dismiss() { screen.parentNode.removeChild(screen); }
  function edits() {
    screen.textContent = "";
    item("h1","Unsaved changes");
    item("p","Write down anything you need before reloading. If another window is open, finish there first.");
    var back = button("Keep this desk open",dismiss);
    batches.forEach(function (batch) {
      batch.forEach(function (op) {
        var text, value = op.value;
        if (op.cut) item("p","Reflection · " + op.name + "\n" + op.cut);
        (op.cuts || []).forEach(function (left) {
          item("p","Priority · " + left.day + "\n" + left.text);
        });
        switch (op.kind) {
          case "RestartShown": case "SampleClock": case "DiscardDraft": case "IdentifyEvents": return;
          case "SetNext": text = "Next step · " + op.task + "\n" + value; break;
          case "AddCapture": text = "Parked thought\n" + value.text; break;
          case "DoneCapture": text = "Put away a parked thought"; break;
          case "SetPriority": text = "Priority " + (op.index + 1) + " · " + op.day + "\n" + value; break;
          case "SetDone": text = "Priority " + (op.index + 1) + (value ? " · Done" : " · Open"); break;
          case "SetPreference":
            text = op.name === "solar" ? "Daylight location change" : op.name + " · " + value;
            break;
          case "SaveNote": text = "Reflection · " + op.name + "\n" + value; break;
          case "PlanTomorrow": text = value.date + "\n" + value.tasks.join("\n"); break;
          case "SaveDraft":
            text = "Draft\n" + Object.keys(value).map(function (k) {
              return Array.isArray(value[k]) ? value[k].join("\n") : value[k];
            }).join("\n");
            break;
          case "AddCard": text = value.join("\n"); break;
          case "AddEvent": case "RemoveEvent":
            text = (op.kind === "AddEvent" ? "Add " : "Remove ") + value.time + "\n" + value.title;
            break;
          case "AddWallpaper": text = "Wallpaper · " + value.name; break;
          case "AddQuote": text = value.text; break;
          case "RemoveWallpaper": text = "Remove wallpaper"; break;
          case "RemoveQuote": text = "Remove quote"; break;
          case "GradeCard": text = "Revision · Card " + (Number(op.name)+1); break;
          case "NextDay": text = "New day · " + value; break;
          case "HoldClock": text = "Clock check"; break;
          default: text = op.kind + " · " + op.duration + " min";
        }
        item("p",text);
      });
    });
    button("Reload saved desk",confirm);
    screen.scrollTop = 0;
    back.focus();
  }
  function confirm() {
    screen.textContent = "";
    item("h1","Discard this tab’s edits?");
    item("p","Reloading discards unsaved changes here and moves editing to this window. Other open windows will lose permission to save.");
    button("Back to changes",edits).focus();
    button("Discard changes and reload",discard);
  }
  document.body.appendChild(screen);
  edits();
}

// Show text that did not fit when two desks were joined.
function showKept(kept, away) {
  interruptWelcome();
  var screen = document.createElement("section");
  screen.id = "editConflict";
  screen.setAttribute("role","dialog");
  screen.setAttribute("aria-modal","true");
  screen.setAttribute("aria-label","Text that did not fit");
  function item(tag, text) {
    var node = document.createElement(tag);
    node.textContent = screenText(text);
    screen.appendChild(node);
    return node;
  }
  function button(text, run) {
    var b = item("button",text);
    b.onclick = function () { screen.parentNode.removeChild(screen); if (run) run(); };
    return b;
  }
  item("h1","Text that did not fit");
  item("p","You changed the same things on your Mac and Kindle. This was left out when they were joined. Write down what you need.");
  var back = button("Keep for later");
  kept.forEach(function (entry) {
    entry.items.forEach(function (left) {
      var title = {note: "Reflection · " + left.day, priority: "Priority", step: "Next step", capture: "Parked thought", quote: "Quote", wallpaper: "Picture"}[left.kind];
      item("p",title ? title + "\n" + (left.text || "") + (left.by ? "\n" + left.by : "") :
        "One whole desk could not be joined. It is kept as a file in the desk folder.");
    });
  });
  button("Do not show again",away);
  document.body.appendChild(screen);
  screen.scrollTop = 0;
  back.focus();
}
