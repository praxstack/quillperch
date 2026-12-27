(function () {
  var root = document.documentElement, screen = document.querySelector(".screen"), frame = screen.querySelector("iframe");
  function fit() { screen.style.setProperty("--fit", screen.clientWidth / 600); }
  fit();
  addEventListener("resize", fit);
  function ready() { fit(); screen.classList.add("ready"); }
  frame.addEventListener("load", ready);
  if (frame.contentDocument && frame.contentDocument.readyState === "complete" && frame.contentDocument.getElementById("rows")) ready();
  var looks = document.querySelectorAll("[data-look]");
  looks.forEach(function (button) {
    button.addEventListener("click", function () {
      frame.contentWindow.postMessage(button.dataset.look, location.origin === "null" ? "*" : location.origin);
      looks.forEach(function (other) { other.setAttribute("aria-pressed", String(other === button)); });
    });
  });

  // Parts of each section come in one after another, once.
  root.classList.add("js");
  document.querySelector(".wide").classList.add("shutter");
  var parts = document.querySelectorAll(".say > *, .stage figure, .top > *, .wall figure, .split h2, dl > div, .split img, .three > div, .two > div, .more, .band > *, .last > *, footer > *");
  var seen = new IntersectionObserver(function (rows) {
    rows.filter(function (row) { return row.isIntersecting; }).forEach(function (row, n) {
      row.target.style.setProperty("--late", n * 0.08 + "s");
      row.target.classList.add("in");
      seen.unobserve(row.target);
    });
  }, {rootMargin: "0px 0px -8% 0px"});
  parts.forEach(function (part) { part.classList.add("enter"); seen.observe(part); });
  seen.observe(document.querySelector(".wide"));

  // The night scenery from the Mac app, one canvas pixel to a block.
  var canvas = document.getElementById("scenery");
  function paint() {
    var box = canvas.getBoundingClientRect(), span = Math.max(161, Math.round(240 * box.width / box.height));
    if (canvas.width === span) return;
    canvas.width = span;
    canvas.height = 240;
    landscape(canvas.getContext("2d"), "night", span);
  }
  paint();
  addEventListener("resize", paint);
})();
