// This opt-in panel never receives a peer address, private key or pairing code.
function deskDelivery(send, token, revision) {
  var panel = el("links"), controls, modes = {}, pending = "", ticket = 0;
  var mode = "paused", running = false, enabled = false;
  show("pairForm", false);
  show("linked", true);
  var linked = el("linked");
  while (linked.children.length > 2) linked.removeChild(linked.lastElementChild);
  controls = document.createElement("div");
  controls.id = "delivery";
  panel.insertBefore(controls, linked);
  function button(parent, text, fn) {
    var b = document.createElement("button");
    b.textContent = text;
    b.onclick = fn;
    parent.appendChild(b);
    return b;
  }
  var row = document.createElement("div");
  controls.appendChild(row);
  ["Paused","Manual","Automatic"].forEach(function (name) {
    var action = name.toLowerCase();
    modes[action] = button(row, name, function () { request(action); });
  });
  var sync = button(controls, "Sync now", function () { request("sync"); });
  var summary = node("p","delivery","");
  summary.setAttribute("role","status");
  var backup = button(controls,"Enable backups…",function () {
    if (enabled) request("disable-backups");
    else { consent.hidden = false; cancel.focus(); }
  });
  var consent = node("div","delivery","");
  consent.hidden = true;
  consent.id = "backupConsent";
  node("p","backupConsent","Send a private copy to your paired Mac? It includes notes, drafts, events, study history and any daylight coordinates. Mac files are unencrypted. Turning backups off leaves earlier files on the Mac.");
  var cancel = button(consent,"Cancel",function () {consent.hidden = true; backup.focus();});
  var allow = button(consent,"Allow backup",function () {consent.hidden = true; request("enable-backups");});
  node("p","delivery","Pausing stops sync. Earlier copies stay on the Mac. Sync starts paused each time you open the app.");
  var latest, edited = false;
  function renderCopy(info) {
    latest = info;
    if (!enabled) {summary.textContent = "Backups off"; return;}
    if (info.conflict) {
      summary.textContent = "Backup conflict. Keep both copies and export this desk separately.";
      return;
    }
    var current = revision();
    if (info.confirmed === current) {
      summary.textContent = "Mac copy verified · Revision " + current;
    } else if (info.legacy) {
      summary.textContent = "Saved here · Update Quillperch on the paired Mac before sending backups.";
    } else if (info.sharing && !info.sharing.backups) {
      summary.textContent = "Saved here · Backups off on the paired Mac. On that Mac, choose Connections → Stop Sharing, then Share from This Mac → Accept private desk backups.";
    } else if (info.refused && info.pending === current) {
      summary.textContent = "Saved here · The paired Mac could not read this backup. Update Quillperch there, or choose an older look here.";
    } else if (info.pending || info.confirmed || edited) {
      var hint = mode === "paused" ? "Choose Manual or Automatic to continue." :
        mode === "manual" && !running ? "Tap Sync now to send it." :
        running ? "Waiting for confirmation." : "Automatic sync will retry.";
      summary.textContent = "Saved here · Backup pending · Revision " + current + ". " + hint;
    } else {
      summary.textContent = "Waiting for a saved edit and sync";
    }
  }
  function lockActions(locked) {
    Object.keys(modes).forEach(function (name) {
      modes[name].disabled = locked && name !== "paused";
    });
    sync.disabled = running || locked;
    backup.disabled = locked;
    allow.disabled = locked;
  }
  function update(info) {
    mode = info.mode;
    window.readerDesk.syncMode = mode;
    enabled = info.backup;
    running = info.running;
    Object.keys(modes).forEach(function (name) {
      modes[name].setAttribute("aria-pressed",String(name === mode));
    });
    show("linked", mode !== "paused");
    sync.hidden = mode !== "manual";
    lockActions(false);
    backup.textContent = enabled ? "Turn off backups" : "Enable backups…";
    renderCopy(info);
    var scopes = info.sharing;
    var disabled = scopes && !scopes.timer && !scopes.calendar ? "Timer and calendar sharing are off" :
      scopes && !scopes.timer ? "Timer sharing is off" :
      scopes && !scopes.calendar ? "Calendar sharing is off" : "";
    put("linkStatus", info.searching ? "Looking for your Mac · Check that both Macs are on the same network and sharing is on." :
      info.adapterOffline ? "Mac unavailable · Local timer ready. Reconnect the saved adapter or choose Paused, then Connections → Change Sender Network." :
      info.unavailable ? "Mac unavailable · Local timer ready. Check sharing on the paired Mac and use the same network." :
      mode === "paused" ? "Paused · Sync stopped" :
      running ? "Checking paired Mac…" :
      disabled ? disabled + " on the paired Mac. Your local timer still works." : mode === "manual" ? "Sync only when you tap" : "Automatic while this desk is visible");
    clearSources();
    if (mode !== "paused" && (info.timer || info.busy)) {
      connected = true;
      alarm = info.timer;
      busy = info.busy;
      lastTimerCheck = alarm ? alarm.asof : null;
    }
    tick();
  }
  function request(action) {
    // Polls are disposable. A visible user action must supersede a poll,
    // and an older response must never restore stale consent or settings.
    if (pending && action !== "paused" &&
        (pending !== "status" || action === "status")) return;
    var current = ++ticket;
    pending = action;
    if (action !== "status") lockActions(true);
    if (action === "paused") {clearSources();tick();}
    send("delivery",token,action,function (code,info) {
      if (current !== ticket) return;
      pending = "";
      if (code !== 200 || !info) {
        clearSources();
        tick();
        lockActions(false);
        latest = null;
        summary.textContent = "Backup status unavailable. Keep your local copy.";
        put("linkStatus","Link settings unconfirmed. Reopen the desk to check.");
        return;
      }
      update(info);
    });
  }
  el("connect").onclick = function () {
    summary.textContent = "Checking backup status…";
    page("links");
    consent.hidden = true;
    request("status");
  };
  el("connect").setAttribute("aria-label","Save status and Mac connection");
  request("status");
  setInterval(function () {
    if (!document.hidden && (running || mode === "automatic")) request("status");
  }, 5000);
  document.addEventListener("visibilitychange",function () {
    if (!document.hidden) request("status");
  });
  return function () {
    edited = true;
    if (latest) renderCopy(latest);
  };
}
