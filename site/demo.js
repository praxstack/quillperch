// The desk on the website: sample tasks, this visitor's clock, no network.
(function () {
  document.body.setAttribute("data-offset", String(-new Date().getTimezoneOffset() * 60));
  var pad = function (n) { return (n < 10 ? "0" : "") + n; };
  function date(n) {
    var d = new Date();
    d.setDate(d.getDate() + n);
    return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate());
  }
  // Nothing typed here is kept. Every visit starts with the same desk.
  var kept = {
    desk: JSON.stringify({
      day: date(0), tasks: ["Review chemistry notes", "Solve four integrals", "Draw a cell diagram", ""], done: [true, false, false, false],
      duration: 25, left: 1500, count: 1, history: {}, journal: {}, reviews: {}, extra: [], theme: "pixel", pet: "cat",
      pixelDefaultApplied: true, face: "both", format: "12", quote: "start",
      events: [{id: "11111111111111111111111111111111", time: date(1) + "T17:00", title: "Study group"}],
    }),
  };
  // The desk reads and writes localStorage.desk, so a plain object will do.
  kept.getItem = function (k) { return kept[k] || null; };
  kept.setItem = function (k, v) { kept[k] = String(v); };
  kept.removeItem = function (k) { delete kept[k]; };
  Object.defineProperty(window, "localStorage", {value: kept, configurable: true});
  // Every request the desk makes is answered as offline.
  window.XMLHttpRequest = function () {
    var x = this;
    x.open = x.setRequestHeader = x.abort = function () {};
    x.send = function () { setTimeout(function () { if (x.onerror) x.onerror(); }, 0); };
  };
  window.addEventListener("message", function (event) {
    if (event.source !== window.parent || !/^(pixel|quiet|press|clean|auto|shelf|type|blueprint|botanical|month)$/.test(event.data)) return;
    state.theme = event.data;
    save();
    rows();
    tick();
    if (window.arrangeTheme) arrangeTheme(state.theme);
    page("home");
  });
})();
