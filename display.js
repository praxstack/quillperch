// Keep the two browser grants independent. Either can disappear during a session.
function initDisplay() {
  var session = /^\?panel=([a-f0-9]{32})$/.exec(location.search);
  if (session) {
    initPanel(session[1]);
    return;
  }
  var button = document.getElementById("display"),
    status = document.getElementById("displayStatus"),
    root = document.documentElement,
    enter = root.requestFullscreen || root.webkitRequestFullscreen ||
      root.webkitRequestFullScreen || root.mozRequestFullScreen || root.msRequestFullscreen,
    leave = document.exitFullscreen || document.webkitExitFullscreen ||
      document.webkitCancelFullScreen || document.mozCancelFullScreen || document.msExitFullscreen,
    active = false, lock = null, pending = null, suspended = false,
    requested = false, wakeReason = "", fullReason = "";

  function full() {
    return (document.fullscreenElement || document.webkitFullscreenElement ||
      document.webkitCurrentFullScreenElement || document.mozFullScreenElement ||
      document.msFullscreenElement) === root || !!document.webkitIsFullScreen;
  }
  function render() {
    var mode = full() ? "Full" : "Window";
    var wake = lock && !lock.released ? "wake locked" : "may sleep";
    status.textContent = active ? mode + " · " + wake : full() ? "Exit fullscreen" : "";
    status.title = active ? (full() ? "Fullscreen" : fullReason) + ". " + wakeReason : "";
    button.textContent = active || full() ? "Exit desk" : "Desk mode";
    button.setAttribute("aria-pressed", String(active || full()));
  }
  function release(token) {
    if (!token || token.released) return;
    try {
      var result = token.release();
      if (result && result.then) result.then(render, render);
    } catch (e) { render(); }
  }
  function suspend() {
    var old = lock;
    pending = lock = null;
    wakeReason = "Wake lock paused";
    release(old);
    render();
  }
  function acquire() {
    if (!active || suspended || document.hidden || pending || (lock && !lock.released)) return;
    if (!navigator.wakeLock || !navigator.wakeLock.request) {
      wakeReason = "Wake lock unavailable";
      render();
      return;
    }
    // A request may resolve after exit, a tab switch, or a new session.
    var ticket = {};
    pending = ticket;
    wakeReason = "Requesting wake lock";
    render();
    function failed() {
      if (pending !== ticket) return;
      pending = null;
      wakeReason = "Wake lock request failed";
      render();
    }
    try {
      navigator.wakeLock.request("screen").then(function (token) {
        if (pending !== ticket) return release(token);
        pending = null;
        lock = token;
        function lost() {
          if (lock !== token) return;
          lock = null;
          wakeReason = "Wake lock released";
          render();
        }
        token.addEventListener("release", lost);
        if (token.released) return lost();
        wakeReason = "Screen wake lock held";
        render();
      }, failed);
    } catch (e) { failed(); }
  }
  function exitFull() {
    if (!full() || !leave) return;
    try {
      var result = leave.call(document);
      if (result && result.then) result.then(render, render);
    } catch (e) { render(); }
  }
  function changed() {
    if (requested && full()) {
      requested = false;
      if (!active) exitFull();
    }
    if (!full()) fullReason = "Windowed mode";
    render();
  }
  function denied() {
    requested = false;
    fullReason = "Fullscreen request failed";
    render();
  }
  button.onclick = function () {
    if (active || full()) {
      active = false;
      document.body.removeAttribute("data-desk");
      suspend();
      exitFull();
      render();
      return;
    }
    active = true;
    document.body.setAttribute("data-desk", "on");
    fullReason = "Fullscreen unavailable";
    if (enter && leave) {
      requested = true;
      fullReason = "Requesting fullscreen";
      try {
        var result = enter.call(root);
        if (result && result.then) result.then(changed, denied);
      } catch (e) { denied(); }
    }
    acquire();
    render();
  };
  function resume() {
    suspended = false;
    if (!document.hidden) acquire();
    render();
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) suspend();
    else resume();
  });
  window.addEventListener("pagehide", function () { suspended = true; suspend(); });
  window.addEventListener("pageshow", resume);
  window.addEventListener("focus", acquire);
  ["fullscreen", "webkitfullscreen", "mozfullscreen", "MSFullscreen"].forEach(function (name) {
    document.addEventListener(name + (name === "MSFullscreen" ? "Change" : "change"), changed);
    document.addEventListener(name + (name === "MSFullscreen" ? "Error" : "error"), denied);
  });
  status.setAttribute("role", "status");
  render();
}

// The Kindle launcher owns window sizing and the temporary power override.
function initPanel(key) {
  var button = document.getElementById("display");
  var status = document.getElementById("displayStatus");
  var active = true;
  function send(action) {
    var req = new XMLHttpRequest();
    req.open("POST", "/panel/" + action, true);
    req.timeout = 4000;
    req.setRequestHeader("X-Desk", "1");
    req.send(key);
  }
  function pulse() {
    if (active && !document.hidden) send("pulse");
  }
  function size() {
    var full = innerHeight === window.screen.height;
    if (active) status.textContent = full ? "Full" : "Window";
    else if (!full) status.textContent = "";
  }
  history.replaceState(null, "", "/");
  document.body.setAttribute("data-desk", "on");
  button.textContent = "Exit desk";
  button.setAttribute("aria-pressed", "true");
  button.onclick = function () {
    active = false;
    clearInterval(timer);
    send("exit");
    document.body.removeAttribute("data-desk");
    status.textContent = "Exiting…";
    initDisplay();
  };
  window.addEventListener("resize", size);
  window.addEventListener("pagehide", function () {
    if (active) send("exit");
  });
  size();
  pulse();
  var timer = setInterval(pulse, 8000);
}
