// Pinned text is never parsed as HTML. Keep runs of plain text together
// so a long list does not create a separate element for every line.
function renderPin(target, text) {
  target.textContent = "";
  function add(tag, value) {
    var part = document.createElement(tag);
    part.textContent = screenText(value);
    target.appendChild(part);
  }
  var lines = [];
  function flush() {
    if (lines.length) add("p", lines.join("\n"));
    lines = [];
  }
  text.split(/\r?\n/).forEach(function (line) {
    if (/^#{1,6} /.test(line)) {
      flush();
      add("h2", line.replace(/^#+ /, ""));
    } else {
      lines.push(line.replace(/^([-*+] )\[[xX]\] /, "✓ ")
        .replace(/^[-*+] \[ \] /, "□ ").replace(/^[-*+] /, "• "));
    }
  });
  flush();
}

var openPin = "";
function drawCaptures() {
  var list = el("captureList"), pins = el("pinList"), found = false;
  var items = (state.captures || []).slice(), slot = -1;
  list.textContent = pins.textContent = "";
  (state.pins || []).forEach(function (pin) {
    var button = node("button", "pinList", pin.name);
    button.setAttribute("aria-expanded", pin.name === openPin);
    button.onclick = function () {
      openPin = openPin === pin.name ? "" : pin.name;
      drawCaptures();
    };
    if (pin.name === openPin) {
      found = true;
      renderPin(el("pinText"), pin.text);
    }
  });
  if (!found) {
    openPin = "";
    el("pinText").textContent = "";
  }
  state.tasks.some(function (task, i) {
    if (task || (state.drafts && state.drafts["task" + i])) return false;
    slot = i;
    return true;
  });
  items.sort(function (a, b) {
    return b.at - a.at || (a.id < b.id ? 1 : a.id > b.id ? -1 : 0);
  }).forEach(function (row) {
    var check = node("button", "captureList", (row.done ? "✓ " : "□ ") + row.text);
    check.setAttribute("aria-pressed", row.done);
    if (row.done) {
      // A tick may be a slip. The thought goes back on the list as a new one.
      check.setAttribute("aria-label", "Put back: " + row.text);
      check.onclick = function () {
        var open = (state.captures || []).some(function (item) { return !item.done && item.text === row.text; });
        var message = open ? "It is already on the list." : addThought(row.text);
        drawCaptures();
        put("captureHint", message || "Back on the list.");
      };
      return;
    }
    check.onclick = function () {
      var message = placeThought(row, "");
      if (message) return put("captureHint", message);
      drawCaptures();
    };
    if (slot < 0) return;
    var long = row.text.length > 56;
    node("button", "captureList", long ? "Use first words as priority" : "Make priority").onclick = function () {
      if (day() !== state.day || state.tasks[slot] || (state.drafts && state.drafts["task" + slot])) return;
      var title = long ? row.text.slice(0,55).replace(/[\uD800-\uDBFF]$/, "") + "…" : row.text;
      var message = placeThought(row, "today", title);
      if (message) return put("captureHint", message);
      drawCaptures();
      put("captureHint", "Added to today’s priorities.");
    };
  });
}

function setupCaptures() {
  var input = el("thought");
  function showDraft() {
    var draft = state.drafts && state.drafts.park;
    input.value = draft ? thoughtLine(draft.text) : "";
    put("captureHint", parkMessage(draft, false));
  }
  el("capture").onclick = function () {
    page("capturePanel");
    thoughtInput(input);
    showDraft();
    drawCaptures();
    input.focus();
  };
  el("captureForm").onsubmit = function (event) {
    event.preventDefault();
    var message = addThought(input.value);
    if (message) return put("captureHint", message);
    showDraft();
    put("captureHint", "Added to the list.");
    drawCaptures();
  };
}
