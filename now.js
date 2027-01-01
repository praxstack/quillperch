// The Now view uses the desk's timer. Only a change of step moves the bar.
var welcomeDue = false, recoverWelcome = true, recoverPark = true, focusPanel = "", later = false, reviewDue = false, choosingTime = false;

// A new day. The plan comes first, then whatever yesterday left unfinished
// takes the empty places and the rest is parked. Ticked work is over. The Go
// store does the same (turnDay in edits.go), so both must give one result.
function turnDay(desk, date) {
  var from = desk.day, plan = desk.tomorrow, due = plan && plan.date <= date;
  var next = due ? plan.tasks.slice() : ["", "", "", ""], left = [];
  desk.tasks.forEach(function (task, i) {
    if (!task || !task.trim() || (desk.done || [])[i]) return;
    if (!due) next[i] = task;
    else if (next.indexOf(task) < 0) left.push(task);
  });
  left = left.filter(function (task) {
    for (var i = 0; i < 4; i++) if (!next[i]) { next[i] = task; return false; }
    return true;
  });
  // A next step stays with its task.
  var steps = {};
  desk.tasks.forEach(function (task, i) {
    var step = desk["step" + i];
    if (task && step && step.task === task && step.text && !(desk.done || [])[i] && !steps["$" + task]) steps["$" + task] = step;
  });
  next.forEach(function (task, i) { if (task && steps["$" + task]) desk["step" + i] = steps["$" + task]; });
  left.forEach(function (task) {
    var rows = (desk.captures || []).slice(), id = parkedID(from + "\n" + task), oldest = -1, step = steps["$" + task];
    if (rows.some(function (row) { return row.id === id; })) return;
    if (rows.length >= 100) {
      rows.forEach(function (row, i) {
        if (row.done && (oldest < 0 || row.at < rows[oldest].at ||
            row.at === rows[oldest].at && row.id < rows[oldest].id)) oldest = i;
      });
      // Every thought is still open. The day's note keeps the task, or the
      // new day's note when that one is full.
      if (oldest < 0) {
        var journal = {}, line = "Unfinished: " + task;
        Object.keys(desk.journal || {}).forEach(function (day) { journal[day] = desk.journal[day]; });
        [from, date].some(function (day) {
          var note = journal[day] || "";
          if (("\n" + note + "\n").indexOf("\n" + line + "\n") >= 0) return true;
          if (note.length + line.length >= 1500) return false;
          journal[day] = note ? note + "\n" + line : line;
          desk.journal = journal;
          return true;
        });
        return;
      }
      rows.splice(oldest, 1);
    }
    rows.push({id: id, text: (task + (step ? " \u00b7 Next: " + step.text : "")).replace(/[\r\n\0]+/g, " "), at: Date.parse(from + "T00:00:00Z"), done: false});
    desk.captures = rows;
  });
  if (due) delete desk.tomorrow;
  desk.tasks = next;
  desk.day = date;
  desk.done = [];
  desk.count = 0;
  return desk;
}
// Both devices may turn the same day apart. One name for one thought keeps it
// from being listed twice. FNV-1a, four times over.
function parkedID(text) {
  var id = "";
  for (var n = 0; n < 4; n++) {
    var h = (2166136261 + n) >>> 0;
    for (var i = 0; i < text.length; i++) {
      h = (h ^ text.charCodeAt(i)) >>> 0;
      h = (((h << 24) >>> 0) + h * 403) % 4294967296;
    }
    id += ("0000000" + h.toString(16)).slice(-8);
  }
  return id;
}

function unfinished(start) {
  for (var n = 0; n < 4; n++) {
    var i = (start + n) % 4;
    if (state.tasks[i] && !state.done[i]) return i;
  }
  return -1;
}
function focusButton(parent, label, run, style) {
  var b = addNode(parent, "button", style, label);
  b.type = "button";
  b.onclick = run;
  return b;
}
function startFocus(minutes) {
  if (state.end || state.clockHold) return;
  choosingTime = true;
  reset(minutes, false);
  toggle();
  choosingTime = false;
  focusPrompts();
}
function justFive() { startFocus(5); }

function paintNow(width, height) {
  var i = unfinished(state.nowIndex || 0), next = unfinished(i + 1);
  var task = state.tasks[i], date = state.day, step = state["step" + i], running = !!state.end;
  var text = step && step.task === task ? step.text : "";
  var key = JSON.stringify([width, height, state.day, i, task, text, next, running, state.rest,
    state.duration, state.tasks.some(Boolean), later]);
  if (key !== shown.key) {
    shown.key = key;
    shown.art = "";
    var box = el("viewBox");
    box.innerHTML = "";
    var cell = addNode(box, "div", "viewCell"), body = addNode(cell, "div", "nowBody");
    el("view").setAttribute("aria-label", "Now");
    focusButton(body, "Desk", leaveView, "nowDesk");
    var title = addNode(body, "div", "nowTitle", task || (state.tasks.some(Boolean) ?
      "All done. Enjoy the rest of your day." : "Add a priority on the desk to begin."));
    var limit = Math.floor(56 * (window.deskPanelScale || 1));
    title.style.fontSize = Math.min(limit, Math.floor(width / 12), Math.floor(height / 13)) + "px";
    if (i >= 0) focusButton(body, text || "Next step", function () { editStep(i); }, "nowStep");
    if (i >= 0 || running) {
      var bar = addNode(body, "div", "nowBar");
      bar.setAttribute("aria-label", (state.rest ? "Break" : "Focus") + ", " + state.duration + " minutes");
      var fill = document.createElement("div");
      fill.id = "nowFill";
      bar.appendChild(fill);
      focusButton(body, running ? "Pause" : "Start", toggle, "nowStart");
    }
    if (i >= 0) {
      focusButton(body, "Done", function () {
        if (state.day !== date || state.tasks[i] !== task || state.done[i]) return;
        state.done[i] = true;
        var remaining = unfinished(i + 1), left = secondsLeft();
        if (remaining >= 0) state.nowIndex = remaining;
        else if (state.end && !state.rest && !state.follow && left > 0) {
          state.left = left;
          state.end = 0;
          state.localSelected = true;
        }
        save();
        rows();
        tick();
      });
      if (next !== i) focusButton(body, "Something else", function () {
        state.nowIndex = next;
        save();
        tick();
      });
      addNode(body, "div");
      if (!running) focusButton(body, "Just 5 minutes", justFive);
    }
    if (running) focusButton(body, "Park it", parkThought);
    else if (later && parked()) focusButton(body, "Parked thoughts", reviewThought);
  }
  if (i >= 0 || running) {
    var size = Math.ceil(25 * Math.max(0, secondsLeft()) / (60 * state.duration)) * 4 + "%";
    if (el("nowFill").style.width !== size) el("nowFill").style.width = size;
  }
}

function sheet(name, title) {
  interruptWelcome();
  var root = el("focusSheet");
  root.innerHTML = "";
  root.hidden = false;
  root.setAttribute("role", "dialog");
  root.setAttribute("aria-label", title);
  root.scrollTop = 0;
  focusPanel = name;
  addNode(root, "h2", "", title);
  return root;
}
function hideSheet() {
  if (focusPanel === "park" || focusPanel === "welcome") flushFocusDraft();
  leaveKeyboard();
  var root = el("focusSheet");
  root.hidden = true;
  root.removeAttribute("role");
  root.innerHTML = "";
  focusPanel = "";
}
function closeSheet() {
  hideSheet();
  tick();
}
function focusForm(title, label, value, limit, cancel, accept, message) {
  var root = sheet(cancel === "Skip" ? "welcome" : "writing", title), form = addNode(root, "form");
  form.id = "focusForm";
  var field = addNode(form, "label", "", label);
  var input = addNode(field, "input");
  input.id = "focusText";
  input.maxLength = limit;
  input.value = value;
  addNode(form, "button", "nowStart", "Save");
  focusButton(form, cancel, closeSheet);
  var note = addNode(form, "p", "", message);
  note.id = "focusNote";
  form.onsubmit = function (e) {
    e.preventDefault();
    var text = input.value.trim();
    if (text.length > limit) note.textContent = "Please use up to " + limit + " characters.";
    else if (!text && focusPanel === "park" && state.drafts && state.drafts.park && state.drafts.park.next) {
      input.value = "";
      input.oninput();
    } else if (!text && limit !== 80) note.textContent = "Write a few words first.";
    else {
      var message = accept(text);
      if (message) note.textContent = message;
      else closeSheet();
    }
  };
  if (cancel !== "Skip") input.focus();
  return input;
}
function editStep(i) {
  var key = "step" + i, task = state.tasks[i], before = state[key], date = state.day;
  focusForm("Next step", task, before && before.task === task ? before.text : "", 80, "Cancel", function (text) {
    if (date !== state.day || task !== state.tasks[i] || before !== state[key])
      return "This priority changed. Write your words down before closing.";
    state[key] = {task: task, text: text};
    if (save() === false) {
      state[key] = before;
      return "Could not save. Your words are still here.";
    }
  });
}
function thoughtLine(text) {
  return text.replace(/\r\n|[\r\n\0]/g, " ");
}
var focusDraftTimer;
function flushFocusDraft() {
  if (window.readerDesk && window.readerDesk.flushDraft) return window.readerDesk.flushDraft();
  if (!focusDraftTimer) return;
  clearTimeout(focusDraftTimer);
  focusDraftTimer = null;
  save();
}
window.addEventListener("pagehide", flushFocusDraft);
document.addEventListener("visibilitychange", function () { if (document.hidden) flushFocusDraft(); });
function focusDraft(input, name) {
  input.oninput = function () {
    var drafts = state.drafts || (state.drafts = {});
    if (name === "park" && !input.value && drafts.park && drafts.park.next) {
      input.value = thoughtLine(drafts.park.next);
      drafts.park = {text:input.value};
      put(input.id === "thought" ? "captureHint" : "focusNote", "");
    } else if (name === "welcome" && !input.value) delete drafts.welcome;
    else if (drafts[name] && drafts[name].next) drafts[name] = {text: input.value, next: drafts[name].next};
    else drafts[name] = {text: input.value};
    if (window.readerDesk && window.readerDesk.delayDraft) return window.readerDesk.delayDraft(name);
    clearTimeout(focusDraftTimer);
    focusDraftTimer = setTimeout(flushFocusDraft, 500);
  };
  input.onblur = flushFocusDraft;
}
var listFull = "Your list is full. Tick some off first.";
function parkMessage(draft, full) {
  var message = full ? listFull : "";
  if (draft && draft.next) message += " These thoughts need more than 280 characters. Save or clear this one to see the next.";
  return message.trim();
}
function returnThought(draft) {
  var drafts = state.drafts || (state.drafts = {});
  drafts.park = draft;
  if (focusPanel === "park") {
    el("focusText").value = thoughtLine(draft.text);
    el("focusNote").textContent = parkMessage(draft, true);
  } else if (el("capturePanel") && el("capturePanel").style.display === "block") {
    el("thought").value = thoughtLine(draft.text);
    put("captureHint", parkMessage(draft, true));
    drawCaptures();
  } else {
    recoverPark = "full";
    focusPrompts();
  }
}
function addThought(text) {
  text = thoughtLine(text).trim();
  if (!text || text.length > 280) return "Write one line of up to 280 characters.";
  var before = state.captures || [], list = before.slice(), oldest = -1;
  if (list.length >= 100) {
    list.forEach(function (row, i) {
      if (row.done && (oldest < 0 || row.at < list[oldest].at ||
          row.at === list[oldest].at && row.id < list[oldest].id)) oldest = i;
    });
    if (oldest < 0) return listFull;
    list.splice(oldest, 1);
  }
  list.push({id: newEventID(before), text: text, at: deskEpoch(), done: false});
  state.captures = list;
  var saved = state.drafts && state.drafts.park;
  if (saved && saved.next) state.drafts.park = {text: saved.next};
  else if (saved) delete state.drafts.park;
  if (save() === false) {
    state.captures = before;
    if (saved) state.drafts.park = saved;
    return "Could not save. Your thought is still here.";
  }
}

function parkThought(full) {
  var draft = state.drafts && state.drafts.park;
  var input = focusForm("Park it", "What would you like to remember?", draft ? thoughtLine(draft.text) : "", 280, "Cancel", function (text) {
    var message = addThought(text);
    if (!message && state.drafts && state.drafts.park) recoverPark = true;
    return message;
  }, parkMessage(draft, full === true));
  focusPanel = "park";
  thoughtInput(input);
}
function thoughtInput(input) {
  input.onpaste = function (event) {
    if (!event.clipboardData) return;
    var text = event.clipboardData.getData("text/plain");
    if (text === thoughtLine(text)) return;
    event.preventDefault();
    var start = input.selectionStart, end = input.selectionEnd;
    var words = thoughtLine(text).slice(0, 280 - input.value.length + end - start).replace(/[\uD800-\uDBFF]$/, "");
    input.value = input.value.slice(0, start) + words + input.value.slice(end);
    input.selectionStart = input.selectionEnd = start + words.length;
    input.oninput();
  };
  focusDraft(input, "park");
}
function parked() {
  return (state.captures || []).filter(function (row) { return !row.done; })[0];
}

// A conversion and its completion are saved together. Check for space at the
// tap, since the other device may have filled a slot while this sheet was open.
function placeThought(row, target, text) {
  if (row) {
    row = (state.captures || []).filter(function (item) {
      return item.id === row.id && item.text === row.text && !item.done;
    })[0];
    if (!row) return "This thought changed. Check the desk again.";
  }
  var plan = state.tomorrow, tasks = state.tasks, index, done;
  if (target === "tomorrow") {
    if (plan && plan.date !== offset(1)) return "Check the date of your plan first.";
    tasks = (plan || state).tasks.slice();
  }
  if (target) {
    var drafts = state.drafts || {};
    for (index = 0; index < 4; index++) {
      var draft = target === "tomorrow" ? drafts.plan && drafts.plan.tasks[index] : drafts["task" + index];
      if (!tasks[index] && !draft) break;
    }
    if (index === 4) return "All four places are in use. Remove a priority first. Your words are still here.";
    tasks[index] = text;
    if (target === "tomorrow") state.tomorrow = {date: offset(1), tasks: tasks};
    else {
      done = state.done.slice();
      state.done[index] = false;
    }
  }
  if (row) row.done = true;
  if (save() === false) {
    if (row) row.done = false;
    if (target) tasks[index] = "";
    if (done) state.done = done;
    state.tomorrow = plan;
    return "Could not save. Your words are still here.";
  }
  if (done) rows();
}
function reviewThought() {
  later = false;
  reviewDue = true;
  var row = parked();
  if (!row) return closeSheet();
  var root = sheet("thoughts", "Parked thoughts");
  addNode(root, "p", "", row.text);
  function place(target) {
    if (target && row.text.length > 56) {
      focusForm("Give it a short title", row.text, "", 56, "Cancel", function (text) {
        return placeThought(row, target, text);
      });
      return;
    }
    var message = placeThought(row, target, row.text);
    if (message) note.textContent = message;
    else closeSheet();
  }
  focusButton(root, "Priority", function () { place("today"); });
  focusButton(root, "Tomorrow", function () { place("tomorrow"); });
  focusButton(root, "Dismiss", function () { place(""); });
  focusButton(root, "Later", function () { later = true; closeSheet(); });
  var note = addNode(root, "p");
}
function interruptWelcome() {
  if (focusPanel !== "welcome") return;
  var input = el("focusText"), draft = state.drafts && state.drafts.welcome;
  if (input.value !== (draft ? draft.text : "")) input.oninput();
  recoverWelcome = true;
  // Navigation is still in progress. A tick here could reopen the sheet.
  hideSheet();
}
function welcomePending() {
  return !state.end && !state.clockHold && !document.body.hasAttribute("data-remote") &&
    (welcomeDue && state.restartDay !== state.day || recoverWelcome && state.drafts && state.drafts.welcome);
}
function showWelcome() {
  var draft = state.drafts && state.drafts.welcome;
  recoverWelcome = false;
  if (welcomeDue) {
    welcomeDue = false;
    state.restartDay = state.day;
    save();
  }
  var input = focusForm("Welcome back", "What is one small thing for today?", draft ? draft.text : "", 56, "Skip", function (text) {
    var saved = state.drafts && state.drafts.welcome;
    if (saved) delete state.drafts.welcome;
    var message = placeThought(null, "today", text);
    if (message && saved) state.drafts.welcome = saved;
    return message;
  });
  focusDraft(input, "welcome");
}
function focusPrompts() {
  var action = el("focusAction"), pending = !state.end && parked();
  var label = state.end ? "Park it" : pending ? "Parked thoughts" : unfinished(state.nowIndex || 0) >= 0 ? "Just 5 minutes" : "";
  if (action.textContent !== label) {
    action.hidden = !label;
    action.textContent = label;
    action.onclick = state.end ? parkThought : pending ? reviewThought : justFive;
  }
  if (state.end) later = reviewDue = false;
  else if (!state.left) reviewDue = true;
  if (focusPanel === "choice" && !state.keepGoing || focusPanel === "thoughts" && (!pending || state.end)) return closeSheet();
  if (focusPanel === "welcome" && (state.end || document.body.hasAttribute("data-remote"))) interruptWelcome();
  if (focusPanel || choosingTime || el("home").hidden || el("edit").style.display === "block") return;
  if (recoverPark) {
    var full = recoverPark === "full";
    recoverPark = false;
    if (state.drafts && state.drafts.park) return parkThought(full);
  }
  if (state.restartDay === state.day) welcomeDue = false;
  if (welcomePending() && !shown.view && !document.hidden && !el("frame").hidden &&
      el("panel").style.display !== "block" && !document.body.hasAttribute("data-writing") &&
      !document.querySelector('[role="dialog"]')) return showWelcome();
  if (state.keepGoing) {
    var root = sheet("choice", "Five minutes done.");
    focusButton(root, "Keep going", function () { if (state.keepGoing) startFocus(20); }, "nowStart");
    focusButton(root, "That's enough", function () { if (state.keepGoing) reset(25); });
    addNode(root, "p", "", "Keep going for 20 more minutes or stop here.");
  } else if (pending && !later && reviewDue) reviewThought();
}
