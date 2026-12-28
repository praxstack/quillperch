// The Kindle app runner embeds a 2011 WebKit. Fill the few gaps this desk uses.
// Current browsers skip every branch. Keep this file to ES5 syntax.
(function () {
  "use strict";
  var probe = document.createElement("div").style;
  var legacy = window.deskLegacy === true || !("transform" in probe);
  if (!Number.isInteger)
    Number.isInteger = function (value) {
      return typeof value === "number" && isFinite(value) && Math.floor(value) === value;
    };
  if (!window.requestAnimationFrame)
    window.requestAnimationFrame = function (run) { return setTimeout(run, 16); };

  if (!window.performance || !performance.now) {
    // This engine has no independent clock. Flag gaps for the helper
    // instead of inventing an elapsed second on wake.
    var last = Date.now(), steady = 0;
    var advance = function () {
      var current = Date.now(), step = current - last;
      last = current;
      if (step < 0 || step > 5000) window.deskClockGap = true;
      else steady += step;
      return steady;
    };
    setInterval(advance, 1000);
    window.performance = window.performance || {};
    window.performance.now = advance;
  }

  if (!("onloadend" in new XMLHttpRequest())) {
    var send = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.send = function (body) {
      var request = this, timer, ended = false;
      function finish() {
        if (ended) return;
        ended = true;
        clearTimeout(timer);
        if (request.onloadend) request.onloadend();
      }
      ["load", "error", "abort"].forEach(function (name) {
        request.addEventListener(name, finish, false);
      });
      if (request.timeout) timer = setTimeout(function () {
        request.abort();
        finish();
      }, request.timeout);
      send.call(request, body);
    };
  }

  // Rewrite what the engine cannot parse. Rotation and landscape sizes depend
  // on viewport units, so callers resolve them for one window size. Dropping
  // flex and grid changes nothing on the reader, which ignores them anyway. It
  // keeps the Mac preview honest, because that engine would obey them.
  window.deskLegacyCss = function (source, width, height) {
    return source
      .replace(/max\(44px, 11%\)/g, "11%")
      .replace(/min\(calc\(100% - 44px\), 89%\)/g, "89%")
      .replace(/(\d*\.?\d+)v([wh])\b/g, function (all, amount, axis) {
        return Math.round(amount * (axis === "w" ? width : height)) / 100 + "px";
      })
      .replace(/calc\((\d*\.?\d+)px - (\d+)px\)/g, function (all, a, b) { return a - b + "px"; })
      .replace(/([;{\s])transform(-origin)?:/g, "$1-webkit-transform$2:")
      // The engine never looks at :empty again after text arrives, so the
      // calendar and sync words stayed hidden. An empty line shows nothing.
      .replace(/[^{};]*:empty\s*\{\s*display:\s*none;?\s*\}/g, "")
      .replace(/:not\(:empty\)/g, "")
      .replace(/overflow-wrap:\s*anywhere/g, "word-wrap: break-word")
      .replace(/overflow-wrap:/g, "word-wrap:")
      .replace(/([;{\s])display:\s*(flex|grid|contents)\b/g, "$1")
      .replace(/([;{\s])text-decoration-thickness:[^;}]*/g, "$1");
  };

  if (!legacy) return;
  // The reader's fonts hold almost no emoji and show a box for each one. Leave
  // those out of what is drawn. The saved words keep them. A joiner is dropped
  // only beside an emoji, because Hindi and Malayalam spelling needs it.
  var absent = "(?:\\ud83c[\\udc00-\\udfff]|\\ud83d[\\udc00-\\udfff]|\\ud83e[\\udc00-\\udfff]|[\\u23e9-\\u23f3\\u23f8-\\u23fa\\u2618\\u2692\\u2694-\\u2696\\u2699\\u26bd\\u26be\\u26c4\\u26c5\\u26c8\\u26ce\\u26cf\\u26d1\\u26d3\\u26d4\\u26e9\\u26ea\\u26f0-\\u26f5\\u26f7-\\u26fa\\u26fd\\u270a\\u270b\\u2728\\u27b0\\u27bf])";
  // Some people and jobs are an emoji, a joiner and a plain symbol.
  var unit = absent + "(?:\\u200d[\\u2194\\u2195\\u2300-\\u27bf\\u2b1b])*";
  var gone = new RegExp("( ?)\\u200d?" + unit + "(?:[ \\u200d]*" + unit + ")*\\u200d?( ?)", "g");
  var swaps = {"\u2705": "\u2714", "\u274c": "\u2716", "\u274e": "\u2716", "\u2753": "?", "\u2754": "?",
    "\u2755": "!", "\u2757": "!", "\u2796": "-", "\u2797": "\u00f7"};
  window.deskPlain = function (text) {
    text = String(text);
    if (!/[\u2300-\u27bf\ufe0e\ufe0f\u20e3\ud83c-\ud83e]/.test(text)) return text;
    var plain = text.replace(/[\ufe0e\ufe0f\u20e3]|\udb40[\udc20-\udc7f]/g, "")
      .replace(/[\u2705\u274c\u274e\u2753-\u2755\u2757\u2796\u2797]/g, function (sign) { return swaps[sign]; })
      .replace(gone, function (all, before, after, at, whole) {
        var end = at + all.length, last = whole.charAt(at - 1), next = whole.charAt(end),
          // A joiner right after an Indian letter is part of that word.
          kept = all.charAt(0) === "\u200d" && /[\u0900-\u0dff]/.test(last) ? "\u200d" : "";
        if (!at || last === "\n" || end >= whole.length || next === "\n") return kept;
        // Keep the words apart, but never put a space before a closing mark or
        // after an opening one. A straight quote is either, so look beyond it.
        if (/[\s(\[]/.test(last) || !before && (/[\u2018\u201c\u00ab]/.test(last) || !after && last === "'" ||
          /(^|[\s(\[\u2014-])["']+$/.test(whole.slice(0, at))) || /\s/.test(next)) return kept;
        // An apostrophe is not a quote.
        if ((before || next === '"') && /^["']+[^"'\s.,!?;:)\]}\u2026\/%\u0964\u0965\u2013\u2014-]/.test(whole.slice(end)) &&
          !/^'(s|t|d|m|re|ve|ll)\b/i.test(whole.slice(end))) return kept + " ";
        return kept + (/[.,!?;:)\]}"'\u2019\u201d\u00bb\u2026\/%\u0964\u0965\u3001\u3002\u300d\uff01\uff09\uff0c\uff1f]/.test(next) ? after : " ");
      });
    return plain || !text ? plain : "(emoji)";
  };
  document.documentElement.setAttribute("data-legacy", "");
  // This engine keeps old styles for everything inside the body when only a body
  // attribute changes, so a closed view could leave the desk hidden. Writing the
  // class again makes it apply the style sheet to the whole page.
  ["setAttribute", "removeAttribute"].forEach(function (name) {
    var change = Element.prototype[name];
    Element.prototype[name] = function (key, value) {
      var before = this === document.body && /^data-/.test(key) ? this.getAttribute(key) : undefined;
      if (name === "setAttribute") change.call(this, key, value);
      else change.call(this, key);
      if (before === undefined || before === this.getAttribute(key)) return;
      var kept = this.className;
      this.className = kept + " restyle";
      this.className = kept;
    };
  });
  var link = document.querySelector('link[rel="stylesheet"]');
  var sheet = document.createElement("style"), source;
  // Viewport sizes change with the native keyboard, so resolve them again.
  function restyle() {
    // This engine also rings what a script focuses. Nobody has a keyboard here,
    // so leave the ring out. The Mac's Kindle layout does not pass this way.
    sheet.textContent = (window.deskPanelCss || window.deskLegacyCss)(source, innerWidth, innerHeight) +
      "\nbutton:focus, input:focus, textarea:focus, div:focus { outline: none }";
  }
  var request = new XMLHttpRequest();
  request.open("GET", "/desk.css", false);
  request.send();
  if (request.status !== 200) return;
  source = request.responseText;
  restyle();
  link.parentNode.replaceChild(sheet, link);
  window.addEventListener("resize", function () {
    restyle();
    // The keyboard just took the lower part of the window.
    var field = document.activeElement;
    if (field && field.form && field.scrollIntoViewIfNeeded) field.scrollIntoViewIfNeeded(true);
  }, false);
}());
