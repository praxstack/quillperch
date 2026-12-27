// Reader only. Rendering the desk and receiving changes are not activity.
function deskPower(renew) {
  "use strict";
  function activeTime() { return window.performance ? performance.now() : Date.now(); }
  var touched = activeTime(), idle = false, running = false, badge = document.createElement("span");
  badge.style.cssText = "position:fixed;top:0;right:0;z-index:9;background:white;color:black;font-size:18px;pointer-events:none";
  document.body.appendChild(badge);
  function touch() {
    touched = activeTime();
    if (!idle) return;
    idle = false;
    if (renew) renew();
  }
  // A swipe on the Kindle arrives as one mousewheel event and no touch.
  ["touchstart", "mousedown", "keydown", "input", "click", "mousewheel"].forEach(function (name) {
    document.addEventListener(name, touch, true);
  });
  return {
    touch: touch,
    want: function () {
      var now = activeTime(), timer = state.end > Date.now() + clockDelta;
      if (running && !timer) touched = now;
      running = timer;
      idle = state.awake !== "always" && !running && now - touched >= 600000;
      return idle ? "idle" : "awake";
    },
    show: function (level) {
      var label = typeof level === "number" && level >= 0 && level <= 15 ? level + "%" : "";
      if (badge.textContent !== label) badge.textContent = label;
    }
  };
}
