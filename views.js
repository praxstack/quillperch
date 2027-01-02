// Full-screen views, wallpapers and the quote library. The desk keeps running
// underneath. A view repaints when the minute or a choice changes, never faster.
var viewList = [
  ["desk", "Desk", '<path d="M8 12h20v14H8zM34 14h18M34 21h14M8 36h44M8 46h44M8 56h44M8 66h30"/>'],
  ["simple", "Simple", '<path stroke-width="4" d="M12 32h7v14h-7zM24 32h7v14h-7zM41 32v14M48 32v14"/><path d="M19 56h22"/>'],
  ["clock", "Clock", '<path stroke-width="6" d="M12 12h13v24H12zM35 12h13v24H35zM18 44v24M35 44h13v24H35z"/>'],
  ["analogue", "Analogue", '<circle cx="30" cy="38" r="23"/><path stroke-width="4" d="M30 38V22M30 38l12 7"/>'],
  ["wallpaper", "Wallpaper", '<path fill="currentColor" d="M2 50l18-28 12 17 8-9 18 20z"/><path fill="#fff" d="M10 52h40v18H10z"/><path stroke-width="3" d="M20 61h20"/>'],
  ["photo", "Photo", '<circle cx="42" cy="18" r="6"/><path fill="currentColor" d="M2 77V52l18-24 14 20 10-11 14 16v24z"/>'],
  ["now", "Now", '<path stroke-width="4" d="M12 28l9 9 18-19M11 53h38M11 62h24"/>']
];
var shown = {view: "", key: "", run: 0, art: "", minute: ""}, knownView, finished = false;
var paperKey = "", quoteKey = "", paperPage = 0, quoteSet = "start", quotePage = 0, dropArmed = "";

function chosenView() {
  var id = state.view || "desk";
  return viewList.some(function (v) { return v[0] === id; }) ? id : "desk";
}
function viewName(id) {
  return viewList.filter(function (v) { return v[0] === id; })[0][1];
}
function addNode(parent, tag, className, text) {
  var x = document.createElement(tag);
  if (className) x.className = className;
  if (text != null) x.textContent = screenText(text);
  parent.appendChild(x);
  return x;
}

// Which picture to draw: a built-in name, or the ID of a picture held here.
function currentPaper() {
  var id = state.wallpaper || "", name = id.replace(/^builtin:/, "");
  if (id !== name && Object.prototype.hasOwnProperty.call(artworks, name)) return id;
  return window.readerDesk && pictureRow(id) ? id : "builtin:fuji";
}
function pictureRow(id) {
  return (state.wallpapers || []).filter(function (row) { return row.id === id; })[0];
}
function drawPaper(box, id, width, height) {
  box.paper = id;
  box.waiting = false;
  if (id.indexOf("builtin:") === 0) {
    box.style.backgroundImage = "";
    box.innerHTML = drawArt(id.slice(8), width, height);
    return;
  }
  box.innerHTML = "";
  box.style.backgroundImage = "url(/v2/asset/" + id + ")";
  probePaper(box);
}
// Sync brings the desk first and its pictures later. Show something plain until
// the file is here, and ask again each minute and whenever a view opens.
function probePaper(box) {
  var id = box.paper, probe = new Image();
  probe.onload = function () {
    if (box.paper !== id || !box.waiting) return;
    box.waiting = false;
    box.innerHTML = "";
    box.style.backgroundImage = "url(/v2/asset/" + id + ")";
  };
  probe.onerror = function () {
    if (box.paper !== id || box.waiting) return;
    box.waiting = true;
    box.style.backgroundImage = "";
    if (box === el("viewArt")) box.innerHTML = drawArt("fuji", box.clientWidth, box.clientHeight);
    else addNode(box, "span", "paperLate", "Not here yet");
  };
  probe.src = "/v2/asset/" + id;
}
function retryPapers() {
  var tiles = el("paperOptions").querySelectorAll(".paperArt");
  [el("viewArt")].concat(Array.prototype.slice.call(tiles)).forEach(function (box) {
    if (box.waiting) probePaper(box);
  });
}

function openView(byHand) {
  var view = chosenView();
  if (view === "desk") return;
  interruptWelcome();
  shown.view = view;
  shown.key = "";
  shown.run = 0;
  finished = false;
  document.body.setAttribute("data-look", view);
  el("view").hidden = false;
  el("view").setAttribute("aria-label", viewName(view) + ". Open the desk");
  el("view").setAttribute("role", view === "now" ? "group" : "button");
  el("viewHint").style.display = view === "now" ? "none" : "block";
  window.scrollTo(0, 0);
  el("frame").scrollTop = 0;
  retryPapers();
  renderView();
  // The helper reveals the frame when the desk script finishes loading.
  if (view === "now" && !shown.key) window.requestAnimationFrame(renderView);
  if (byHand) el("view").focus();
}
function closeView() {
  if (!shown.view) return;
  shown.view = "";
  document.body.removeAttribute("data-look");
  el("view").hidden = true;
  el("viewPark").hidden = true;
  illustratedTap.opened();
}
function leaveView() {
  closeView();
  page("home");
  if (!el("viewBack").hidden) el("viewBack").focus();
}
function useView(id) {
  state.view = knownView = id;
  save();
  page("home");
  renderView();
  if (id === "desk") el("faces").focus();
  else openView(true);
}

// Largest type that fits the given box. Digits are measured as zeros, so the
// size stays put while the minutes change.
function fitType(node, width, height, limit) {
  var text = node.textContent;
  node.textContent = text.replace(/\d/g, "0");
  node.style.fontSize = "100px";
  var size = Math.min(width / Math.max(1, node.offsetWidth) * 100, height / 0.78, limit || 9999);
  node.textContent = text;
  node.style.fontSize = Math.floor(size) + "px";
}
function bigDial(h, m) {
  var ticks = "", hours = "", numbers = "";
  for (var i = 0; i < 60; i++) {
    var a = i * Math.PI / 30, sin = Math.sin(a), cos = -Math.cos(a);
    var mark = "M" + (200 + sin * 186).toFixed(1) + " " + (200 + cos * 186).toFixed(1) + "L" +
      (200 + sin * (i % 5 ? 176 : 162)).toFixed(1) + " " + (200 + cos * (i % 5 ? 176 : 162)).toFixed(1);
    if (i % 5) ticks += mark;
    else {
      hours += mark;
      numbers += '<text x="' + (200 + sin * 136).toFixed(1) + '" y="' + (214 + cos * 136).toFixed(1) + '">' + (i / 5 || 12) + "</text>";
    }
  }
  return '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 400" width="100%" height="100%" aria-hidden="true">' +
    '<g fill="none" stroke="currentColor"><circle cx="200" cy="200" r="195" stroke-width="6"/>' +
    '<path stroke-width="3" d="' + ticks + '"/><path stroke-width="9" d="' + hours + '"/></g>' +
    '<g fill="currentColor" text-anchor="middle" font-size="40" font-weight="bold">' + numbers + "</g>" +
    '<g stroke="currentColor" stroke-linecap="round"><path stroke-width="17" d="M200 222V108" transform="rotate(' + (h % 12 * 30 + m / 2) + ' 200 200)"/>' +
    '<path stroke-width="10" d="M200 232V46" transform="rotate(' + m * 6 + ' 200 200)"/></g>' +
    '<circle cx="200" cy="200" r="15" fill="currentColor"/></svg>';
}
function viewTimer() {
  var remote = document.body.hasAttribute("data-remote") && readMirror();
  if (remote) return remote.minutes + " min · Kitestring " + remote.kind;
  if (state.end) return Math.max(1, Math.ceil(secondsLeft() / 60)) + " min · " + (state.rest ? "Break" : "Focus");
  return finished ? (state.rest ? "Break done" : "Focus done") : "";
}
// Another device may add or remove rows while a library is open.
function libraryKey(list, pick) { return JSON.stringify([state[list], state[pick], state.quote]); }
function renderView() {
  if (el("wallpapers").style.display === "block" && paperKey !== libraryKey("wallpapers", "wallpaper")) showPapers(paperPage);
  if (el("quotes").style.display === "block" && quoteKey !== libraryKey("myQuotes", "quotePick")) showQuotes(quotePage);
  var view = chosenView(), back = el("viewBack");
  if (knownView !== view) {
    // On launch, finish the welcome on the desk before opening the saved view.
    if (!knownView && (focusPanel === "welcome" || welcomePending())) return;
    // The first run, or a choice made on the other device. Never cover work.
    var idle = !el("home").hidden && el("edit").style.display !== "block" && !document.body.hasAttribute("data-writing");
    if (idle || view === "desk") {
      knownView = view;
      closeView();
      if (view !== "desk") return openView();
    }
  }
  var name = view === "desk" ? "" : "‹ " + viewName(view);
  if (back.textContent !== name) {
    back.textContent = name;
    back.setAttribute("aria-label", "Back to the " + viewName(view).toLowerCase() + " view");
    back.hidden = !name;
    if (name) document.body.setAttribute("data-back", "");
    else document.body.removeAttribute("data-back");
  }
  var d = now(), minute = day() + pad(d.getUTCHours()) + pad(d.getUTCMinutes()), turned = minute !== shown.minute;
  shown.minute = minute;
  if (turned) retryPapers();
  if (!shown.view) return;
  var root = el("view"), width = root.clientWidth, height = root.clientHeight;
  if (!width || !height) return;
  var hidePark = !state.end || view === "now";
  if (el("viewPark").hidden !== hidePark) el("viewPark").hidden = hidePark;
  if (view === "now") return paintNow(width, height);
  if (turned && shown.key) el("viewHint").style.display = "none";
  // A timer that simply runs out waits for the next minute. A person’s tap,
  // here or on the other device, shows at once.
  var ranOut = shown.run && !state.end && !state.left;
  var remote = document.body.hasAttribute("data-remote");
  if (finished && state.left > 0) {
    finished = false;
    shown.key = "";
  }
  var line = view === "clock" || view === "analogue" ? quoteToday() : "";
  function key(run) {
    // A picture alone shows no clock, so only a timer makes it follow the minute.
    return JSON.stringify([view === "photo" && !run && !remote ? day() : minute, view, state.theme, state.format,
      state.quote, state.quotePick, state.quoteStep, state.dial, state.digits, line, currentPaper(), width, height, run, remote]);
  }
  if (shown.key === key(ranOut ? shown.run : state.end || 0)) return;
  if (ranOut) finished = true;
  if (state.end) finished = false;
  shown.run = state.end || 0;
  shown.key = key(shown.run);
  paintView(view, width, height, d);
}
function paintView(view, width, height, d) {
  var box = el("viewBox"), art = el("viewArt"), wide = width > height, small = Math.min(width, height);
  var parts = timeText(pad(d.getUTCHours()) + ":" + pad(d.getUTCMinutes())).split(" ");
  var weekday = "Sunday Monday Tuesday Wednesday Thursday Friday Saturday".split(" ")[d.getUTCDay()];
  var date = d.getUTCDate() + " " + "January February March April May June July August September October November December".split(" ")[d.getUTCMonth()];
  var timer = viewTimer(), picture = view === "wallpaper" || view === "photo", id = picture ? currentPaper() : "";
  var artKey = id + width + "x" + height;
  if (shown.art !== artKey) {
    shown.art = artKey;
    if (picture) drawPaper(art, id, width, height);
    else {
      art.paper = "";
      art.waiting = false;
      art.innerHTML = "";
      art.style.backgroundImage = "";
    }
  }
  var cell, node, room;
  // Keep clear of the hint. The space stays when it goes, so nothing jumps.
  var unit = window.deskPanelScale || 1;
  var gap = picture ? 0 : Math.max(Math.round(46 * unit), Math.round(small * 0.07));
  height -= gap;
  function column() {
    cell = addNode(box, "div", "viewCell");
    cell.style.paddingTop = gap + "px";
  }
  function type(parent, className, text, w, h, limit) {
    var line = addNode(addNode(parent, "div", className), "span", "", text);
    if (className === "viewTime" && drawnDigits()) {
      var art = digitArt(text, drawnDigits()), high = Math.floor(Math.min(w / art.ratio, h * 0.86));
      line.className = "digitArt";
      line.style.fontSize = high + "px";
      line.style.height = high + "px";
      line.style.width = Math.floor(high * art.ratio) + "px";
      line.setAttribute("role", "img");
      line.setAttribute("aria-label", text);
      line.innerHTML = art.svg;
    } else fitType(line, w, h, limit);
    return line;
  }
  function time(parent, w, h) {
    var line = type(parent, "viewTime", parts[0], parts[1] ? w * 0.86 : w, h);
    if (parts[1]) addNode(line, "small", "", parts[1]);
    line.parentNode.style.paddingBottom = Math.round(small * 0.035) + "px";
  }
  function foot(parent, w, quoted) {
    if (timer) type(parent, "viewTimer", timer, w * 0.84, small * 0.075);
    else if (quoted && quoteToday()) {
      var line = quoteToday(), size = Math.round(small * (line.length > 110 ? 0.042 : line.length > 60 ? 0.049 : 0.057));
      node = addNode(parent, "div", "viewQuote", line);
      node.style.maxWidth = Math.round(w * 0.92) + "px";
      node.style.fontSize = size + "px";
      while (!fits() && size > Math.round(16 * unit)) node.style.fontSize = --size + "px";
    }
  }
  // The box is a table, so it grows past the screen when its text does not fit.
  function fits() { return box.offsetHeight <= height + gap; }
  function draw() {
    box.innerHTML = "";
    column();
    if (view === "simple") {
      time(cell, width * 0.88, height * 0.4);
      type(cell, "viewDay", weekday, width * 0.8, small * 0.085);
      type(cell, "viewDate", date, width * 0.8, small * 0.07);
      foot(cell, width);
    } else if (view === "clock") {
      if (wide) time(cell, width * 0.94, height * 0.5 * room);
      else {
        var pair = parts[0].split(":");
        type(cell, "viewTime", pair[0], width * 0.94, height * 0.34 * room).style.lineHeight = "0.84";
        node = type(cell, "viewTime", pair[1], width * 0.94, height * 0.34 * room);
        node.style.lineHeight = "0.84";
        // Both rows share one size. A single hour digit would grow otherwise.
        cell.firstChild.firstChild.style.fontSize = node.style.fontSize;
      }
      type(cell, "viewDate", (parts[1] && !wide ? parts[1] + " · " : "") + weekday.slice(0, 3) + " " + date, width * 0.9, small * 0.062);
      foot(cell, width, true);
    } else if (view === "analogue") {
      var side = Math.floor((wide ? Math.min(height * 0.94, width * 0.56) : Math.min(width * 0.92, height - small * 0.43)) * room);
      var face = addNode(cell, "div", "viewDial"), rest = wide ? width - side - small * 0.1 : width;
      face.style.width = face.style.height = side + "px";
      if (!state.dial || state.dial === "classic") face.innerHTML = bigDial(d.getUTCHours(), d.getUTCMinutes());
      else {
        face.innerHTML = makeDial(state.dial);
        turnDial(face, d.getUTCHours(), d.getUTCMinutes());
        for (var hands = face.querySelectorAll("[id]"), hand = 0; hand < hands.length; hand++) hands[hand].removeAttribute("id");
      }
      if (wide) {
        cell.style.width = Math.round(side + small * 0.08) + "px";
        column();
      }
      type(cell, "viewDay", weekday, rest * 0.86, small * 0.07);
      type(cell, "viewDate", date, rest * 0.86, small * 0.055);
      foot(cell, rest, true);
    } else {
      cell.className += " viewLow";
      // Some portrait drawings have their subject low down. A flat plaque goes under it.
      var under = !wide && view === "wallpaper" && !id.indexOf("builtin:") && artworks[id.slice(8)][2];
      cell.style.paddingBottom = Math.round(height * (under ? 0.02 : wide ? 0.06 : 0.075)) + "px";
      if (wide) {
        // Landscape drawings keep their subject away from the lower left.
        cell.style.textAlign = "left";
        cell.style.paddingLeft = Math.round(small * 0.06) + "px";
      }
      if (view === "wallpaper" || timer) {
        var plaque = addNode(cell, "div", under ? "viewPlaque viewFlat" : "viewPlaque");
        if (under) {
          time(addNode(plaque, "div", "viewPart"), width * 0.52, height * (0.97 - under) * 0.5);
          plaque = addNode(plaque, "div", "viewPart");
          type(plaque, "viewDay", weekday, width * 0.32, height * 0.026);
          type(plaque, "viewDate", date, width * 0.32, height * 0.026);
        } else if (view === "wallpaper") {
          time(plaque, small * (wide ? 0.66 : 0.8), height * 0.2);
          type(plaque, "viewDate", weekday + " " + date, small * (wide ? 0.6 : 0.68), small * 0.044);
        }
        foot(plaque, small * (under ? 0.36 : wide ? 0.66 : 0.72));
      }
    }
  }
  // Shrink a long quote first, then the clock above it. Never cut the text.
  for (room = 1; room > 0.4; room -= 0.08) {
    draw();
    if (fits()) break;
  }
  el("view").setAttribute("aria-label", viewName(view) + ", " + (view === "photo" ? "" : parts.join(" ") + ", ") + weekday + " " + date +
    (timer ? ", " + timer : "") + ". Open the desk");
}
function viewOptions() {
  var root = el("viewOptions");
  root.innerHTML = "";
  viewList.forEach(function (v) {
    var b = addNode(root, "button");
    b.innerHTML = '<svg xmlns="http://www.w3.org/2000/svg" class="viewIcon" viewBox="0 0 60 80" width="42" height="56" aria-hidden="true" ' +
      'fill="none" stroke="currentColor" stroke-width="2">' + v[2] + '<rect x="1" y="1" width="58" height="78"/></svg>';
    addNode(b, "span", "", v[1]);
    b.setAttribute("aria-pressed", String(v[0] === chosenView()));
    if (v[0] === chosenView()) b.className = "selected";
    b.onclick = function () { useView(v[0]); };
  });
}
// Shared by both libraries. Pages suit e-ink better than a long scroll.
function turner(prefix, at, pages, go) {
  put(prefix + "Page", at + 1 + " / " + pages);
  el(prefix + "Page").parentNode.style.display = pages > 1 ? "block" : "none";
  el(prefix + "Prev").disabled = at < 1;
  el(prefix + "Next").disabled = at >= pages - 1;
  el(prefix + "Prev").onclick = function () { go(at - 1); };
  el(prefix + "Next").onclick = function () { go(at + 1); };
}

function wallpapers() {
  page("wallpapers");
  var at = paperList().map(function (row) { return row.id; }).indexOf(currentPaper());
  showPapers(Math.floor(Math.max(0, at) / 6));
}
function paperList() {
  var list = Object.keys(artworks).map(function (name) { return {id: "builtin:" + name, name: artworks[name][0]}; });
  return window.readerDesk ? (state.wallpapers || []).concat(list) : list;
}
function canAddPicture() {
  // The reader's engine can parse a file field but never opens a picker.
  if (document.documentElement.hasAttribute("data-legacy")) return false;
  if (!window.readerDesk || !window.readerDesk.addPicture) return false;
  if (!window.FileReader || !window.Uint8Array) return false;
  var file = document.createElement("input"), canvas = document.createElement("canvas");
  file.type = "file";
  return file.type === "file" && !file.disabled && !!(canvas.getContext && canvas.getContext("2d"));
}
function showPapers(at, note) {
  var list = paperList(), pages = Math.ceil(list.length / 6), root = el("paperOptions"), current = currentPaper();
  paperPage = Math.max(0, Math.min(at, pages - 1));
  paperKey = libraryKey("wallpapers", "wallpaper");
  root.innerHTML = "";
  list.slice(paperPage * 6, paperPage * 6 + 6).forEach(function (row) {
    var b = addNode(root, "button"), art = addNode(b, "span", "paperArt");
    drawPaper(art, row.id, 120, 160);
    addNode(b, "span", "paperName", row.name);
    b.setAttribute("aria-pressed", String(row.id === current));
    if (row.id === current) b.className = "selected";
    b.onclick = function () {
      state.wallpaper = row.id;
      save();
      showPapers(paperPage);
      root.querySelector('[aria-pressed="true"]').focus();
    };
  });
  turner("paper", paperPage, pages, showPapers);
  var held = window.readerDesk && pictureRow(current), adding = canAddPicture();
  dropArmed = "";
  el("addPicture").style.display = adding ? "" : "none";
  el("removePicture").style.display = held ? "" : "none";
  put("removePicture", "Remove picture");
  put("paperNote", note || (adding ? "Pick a drawing, or add a picture of your own." :
    window.readerDesk ? "Add your own pictures in the Mac app." : "Your own pictures need the Mac app."));
}
function addPictureFile(file) {
  var image = new Image(), reader = new FileReader();
  function failed(text) {
    put("paperNote", text || "That file could not be read as a picture.");
  }
  put("paperNote", "Adding picture…");
  image.onerror = function () { failed(); };
  image.onload = function () {
    var bytes;
    var size = pictureSize(image.naturalWidth, image.naturalHeight);
    try { bytes = grayPng(grayPixels(image, size[0], size[1]), size[0], size[1]); } catch (e) { return failed(); }
    window.readerDesk.addPicture(bytes, function (code, result) {
      if (code !== 200 || !result || !/^[0-9a-f]{64}$/.test(result.id)) return failed("The picture was not saved. Try again.");
      if (!pictureRow(result.id)) {
        if ((state.wallpapers || []).length >= 24) return failed("24 pictures is the limit. Remove one first.");
        var name = file.name.replace(/\.[^.]*$/, "").replace(/[\u0000-\u001f]/g, "").slice(0, 60)
          .replace(/[\ud800-\udbff](?![\udc00-\udfff])/g, "").replace(/(^|[^\ud800-\udbff])[\udc00-\udfff]/g, "$1");
        state.wallpapers = (state.wallpapers || []).concat([{id: result.id, name: name || "Picture"}]);
      }
      state.wallpaper = result.id;
      save();
      showPapers(0, "Picture added.");
    });
  };
  // The page's security policy allows data addresses but not blob addresses.
  reader.onerror = function () { failed(); };
  reader.onload = function () {
    // Browsers draw the first part of a damaged file and call it loaded.
    if (cutShort(new Uint8Array(reader.result))) return failed("That picture is incomplete. Copy the file again.");
    reader.onload = function () { image.src = reader.result; };
    reader.readAsDataURL(file);
  };
  reader.readAsArrayBuffer(file);
}
function cutShort(b) {
  var at;
  function starts(text) {
    for (var i = 0; i < text.length; i++) if (b[i] !== text.charCodeAt(i)) return false;
    return true;
  }
  if (starts("\u0089PNG")) {
    for (at = 8; at + 12 <= b.length; at += 12 + b[at] * 16777216 + b[at + 1] * 65536 + b[at + 2] * 256 + b[at + 3])
      if (b[at + 4] === 73 && b[at + 5] === 69 && b[at + 6] === 78 && b[at + 7] === 68) return false;
    return true;
  }
  if (starts("\u00ff\u00d8")) {
    // Skip the headers, because a thumbnail in there has an end mark of its own.
    for (at = 2; at + 4 <= b.length && b[at] === 255 && b[at + 1] !== 218; ) at += b[at + 1] === 255 ? 1 : 2 + b[at + 2] * 256 + b[at + 3];
    for (; at + 1 < b.length; at++) if (b[at] === 255 && b[at + 1] === 217) return false;
    return true;
  }
  return false;
}
// The desk keeps at most 800 by 800. The long side becomes 800, unless that
// leaves the short side under 600. Then the short side is 600 and the long side
// is cropped, so a screen held the same way as the picture gets every dot.
// kindle/pixel/picture.go follows the same rule.
function pictureSize(width, height) {
  var scale = Math.max(800 / Math.max(width, height), 600 / Math.min(width, height));
  return [Math.min(800, Math.round(width * scale)), Math.min(800, Math.round(height * scale))];
}
// Crop to fill, on white, then read one brightness value for each pixel.
function grayPixels(image, width, height) {
  var canvas = document.createElement("canvas"), scale = Math.max(width / image.naturalWidth, height / image.naturalHeight);
  var w = image.naturalWidth * scale, h = image.naturalHeight * scale;
  if (!isFinite(scale)) throw new Error("Empty picture");
  canvas.width = width;
  canvas.height = height;
  var ctx = canvas.getContext("2d");
  ctx.fillStyle = "white";
  ctx.fillRect(0, 0, width, height);
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(image, (width - w) / 2, (height - h) / 2, w, h);
  var data = ctx.getImageData(0, 0, width, height).data, gray = new Float32Array(width * height);
  for (var i = 0; i < gray.length; i++)
    gray[i] = data[i * 4] * 0.299 + data[i * 4 + 1] * 0.587 + data[i * 4 + 2] * 0.114;
  return gray;
}
// The canvas can only write colour PNG files, and the desk stores grayscale.
// E-ink shows 16 levels, so diffuse to those and pack two pixels in each byte.
function grayPng(gray, width, height) {
  var stride = Math.ceil(width / 2) + 1, raw = new Uint8Array(stride * height), x, y, i;
  for (y = 0; y < height; y++)
    for (x = 0; x < width; x++) {
      i = y * width + x;
      var level = Math.max(0, Math.min(15, Math.round(gray[i] / 17))), miss = gray[i] - level * 17;
      raw[y * stride + 1 + (x >> 1)] |= x % 2 ? level : level << 4;
      if (x + 1 < width) gray[i + 1] += miss * 7 / 16;
      if (y + 1 < height) {
        if (x) gray[i + width - 1] += miss * 3 / 16;
        gray[i + width] += miss * 5 / 16;
        if (x + 1 < width) gray[i + width + 1] += miss / 16;
      }
    }
  var out = [137, 80, 78, 71, 13, 10, 26, 10], table = [];
  function word(list, v) { list.push(v >>> 24 & 255, v >>> 16 & 255, v >>> 8 & 255, v & 255); }
  for (i = 0; i < 256; i++) {
    var c = i;
    for (x = 0; x < 8; x++) c = c & 1 ? 0xedb88320 ^ c >>> 1 : c >>> 1;
    table[i] = c >>> 0;
  }
  function chunk(name, body) {
    var crc = 0xffffffff;
    word(out, body.length);
    function add(b) { out.push(b); crc = table[(crc ^ b) & 255] ^ crc >>> 8; }
    for (var j = 0; j < 4; j++) add(name.charCodeAt(j));
    for (j = 0; j < body.length; j++) add(body[j]);
    word(out, ~crc);
  }
  var head = [], packed = [120, 1], a = 1, b = 0;
  word(head, width);
  word(head, height);
  head.push(4, 0, 0, 0, 0);
  // Stored blocks need no compressor and still fit well inside the limit.
  for (var at = 0; at < raw.length; at += 65535) {
    var size = Math.min(65535, raw.length - at);
    packed.push(at + size === raw.length ? 1 : 0, size & 255, size >> 8, ~size & 255, ~size >> 8 & 255);
    for (i = at; i < at + size; i++) {
      packed.push(raw[i]);
      a = (a + raw[i]) % 65521;
      b = (b + a) % 65521;
    }
  }
  packed.push(b >> 8, b & 255, a >> 8, a & 255);
  chunk("IHDR", head);
  chunk("IDAT", packed);
  chunk("IEND", []);
  return new Uint8Array(out);
}

function quoteLibrary(set) {
  page("quotes");
  var picked = state.quote === "pick" && findQuote(state.quotePick), at = 0;
  quoteSet = set || (picked ? (/^[0-9a-f]{32}$/.test(picked.id) ? "mine" : picked.id.split("-")[0]) : quoteSet);
  quoteList(quoteSet).forEach(function (row, i) { if (picked && row.id === picked.id) at = Math.floor(i / 6); });
  showQuotes(at);
}
function showQuotes(at, note) {
  var sets = el("quoteSets"), root = el("quoteRows"), list = quoteList(quoteSet), pages = Math.max(1, Math.ceil(list.length / 6));
  quotePage = Math.max(0, Math.min(at, pages - 1));
  quoteKey = libraryKey("myQuotes", "quotePick");
  sets.innerHTML = root.innerHTML = "";
  quoteSets.forEach(function (set) {
    var b = addNode(sets, "button", set[0] === quoteSet ? "selected" : "", set[1]);
    b.setAttribute("aria-pressed", String(set[0] === quoteSet));
    b.onclick = function () {
      quoteSet = set[0];
      showQuotes(0);
      sets.querySelector('[aria-pressed="true"]').focus();
    };
  });
  list.slice(quotePage * 6, quotePage * 6 + 6).forEach(function (row) {
    var line = addNode(root, "div", quoteSet === "mine" ? "quoteRow own" : "quoteRow");
    var b = addNode(line, "button", "quotePick", row.text), chosen = state.quote === "pick" && state.quotePick === row.id;
    if (row.by) addNode(b, "small", "", row.by);
    b.setAttribute("aria-pressed", String(chosen));
    if (chosen) b.className += " selected";
    b.onclick = function () {
      state.quote = "pick";
      state.quotePick = row.id;
      save();
      tick();
      showQuotes(quotePage);
      root.querySelector('[aria-pressed="true"]').focus();
    };
    if (quoteSet !== "mine") return;
    var drop = addNode(line, "button", "quoteDrop", "Remove");
    drop.setAttribute("aria-label", "Remove " + row.text);
    drop.onclick = function () {
      twice(drop, "Tap again", function () {
        state.myQuotes = state.myQuotes.filter(function (q) { return q.id !== row.id; });
        if (state.quotePick === row.id) {
          state.quotePick = "";
          if (state.quote === "pick") state.quote = "mix";
        }
        save();
        tick();
        showQuotes(quotePage, "Line removed.");
      });
    };
  });
  turner("quote", quotePage, pages, showQuotes);
  el("quoteForm").style.display = quoteSet === "mine" ? "block" : "none";
  put("quoteNote", note || (quoteSet === "mine" && !list.length ? "Add a line of your own below." : "Tap a line to keep it on the desk."));
}
// The desk script calls this once its helpers and state exist.
function setupViews() {
  el("view").onkeydown = function (e) {
    if (shown.view === "now" && e.keyCode !== 27) return;
    if (e.keyCode !== 13 && e.keyCode !== 32 && e.keyCode !== 27) return;
    e.preventDefault();
    leaveView();
  };
  window.addEventListener("resize", function () { if (shown.view) renderView(); }, false);
  el("removePicture").onclick = function () {
    var id = currentPaper();
    if (dropArmed !== id) {
      dropArmed = id;
      put("removePicture", "Tap again to remove");
      return;
    }
    state.wallpapers = state.wallpapers.filter(function (row) { return row.id !== id; });
    state.wallpaper = "";
    save();
    showPapers(0, "Picture removed.");
  };
  el("addPicture").onclick = function () {
    if ((state.wallpapers || []).length >= 24) return put("paperNote", "24 pictures is the limit. Remove one first.");
    var file = document.createElement("input");
    file.type = "file";
    file.accept = "image/*";
    file.id = "pictureFile";
    file.style.display = "none";
    var old = el("pictureFile");
    if (old) old.parentNode.removeChild(old);
    el("wallpapers").appendChild(file);
    file.onchange = function () { if (file.files[0]) addPictureFile(file.files[0]); };
    file.click();
  };
  el("quoteForm").onsubmit = function (e) {
    e.preventDefault();
    var text = el("quoteText").value.replace(/\s+/g, " ").trim(), by = el("quoteBy").value.trim();
    if (!text) return;
    if ((state.myQuotes || []).length >= 200) return put("quoteNote", "200 lines is the limit. Remove one first.");
    state.myQuotes = (state.myQuotes || []).concat([{id: newEventID(), text: text, by: by}]);
    if (state.drafts) delete state.drafts.quote;
    var kept = save() !== false;
    this.reset();
    leaveKeyboard();
    showQuotes(Math.floor((state.myQuotes.length - 1) / 6),
      kept ? "Line added." : "Not saved. Storage is full or blocked, so this line lasts only until the page closes.");
    tick();
  };
}
