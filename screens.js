// Physical pixels belong to the driver. Size the page in the CSS pixels the
// browser gives us. Turning the desk never turns the native window.
var deskPanels = [[600, 800], [758, 1024], [1072, 1448], [1236, 1648], [1264, 1680]];

function deskPanel(width) {
  for (var i = 0; i < deskPanels.length; i++)
    if (deskPanels[i][0] === width) return deskPanels[i];
  return null;
}

(function () {
  "use strict";
  if (document.body.hasAttribute("data-native-mac")) return;
  var legacy = window.deskLegacy === true || !("transform" in document.body.style);
  var hosted = /^\?panel=/.test(location.search), upright;
  var base = deskPanels[0][0], last = deskPanels[deskPanels.length - 1][0];

  // Keep the scale while the keyboard borrows part of the height. A browser
  // that already gives us the original page width needs no second enlargement.
  function scale() {
    if (innerWidth <= base || innerWidth > last) return 1;
    if (legacy && innerWidth < innerHeight) upright = innerWidth;
    if (deskPanel(innerWidth) || hosted || innerWidth === upright)
      return innerWidth / base;
    return 1;
  }
  // Scale lengths and media breakpoints together. The reader draws text and
  // SVG at the final size. Percentages and unitless line heights stay intact.
  function lengths(css, factor) {
    if (factor === 1) return css;
    function scaled(n) { return Math.round(n * factor * 1000) / 1000; }
    // Background drawings use unitless SVG dimensions. Keep their original
    // coordinates so a bookmark or a reel still fills exactly one tile.
    return css.replace(/(\d*\.?\d+)px\b/g, function (all, n) { return scaled(n) + "px"; })
      .replace(/(%3Csvg [^"]*?)width='(\d+)' height='(\d+)'( viewBox='[^']*')?/g, function (all, tag, w, h, box) {
        return tag + "width='" + scaled(w) + "' height='" + scaled(h) + "'" +
          (box || " viewBox='0 0 " + w + " " + h + "'");
      });
  }
  function sheet(name) {
    var link = document.querySelector('link[href="/' + name + '.css"]'), style, source, previous = 1;
    return function (factor) {
      if (!link || previous === factor) return;
      if (!style) {
        var request = new XMLHttpRequest();
        request.open("GET", link.getAttribute("href"), false);
        request.send();
        if (request.status !== 200) throw new Error("Cannot load the screen styles.");
        source = request.responseText;
        style = document.createElement("style");
        link.parentNode.replaceChild(style, link);
      }
      style.textContent = lengths(source, factor);
      previous = factor;
    };
  }
  var views = sheet("views");
  function resize() {
    var factor = scale();
    window.deskPanelScale = factor;
    if (factor > 1) document.documentElement.setAttribute("data-large-panel", "");
    else document.documentElement.removeAttribute("data-large-panel");
    views(factor);
    return factor;
  }
  if (legacy && !hosted) {
    window.deskPanelCss = function (source, width, height) {
      var factor = resize();
      return lengths(window.deskLegacyCss(source, width / factor, height / factor), factor);
    };
  } else {
    var desk = sheet("desk");
    var fit = function () { desk(resize()); };
    fit();
    window.addEventListener("resize", fit, false);
  }
}());
