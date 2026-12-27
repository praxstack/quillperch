// Deliberately independent of desk.js. Never initialize, roll over or upload a desk.
(function () {
  var result = document.getElementById("result");
  var link = document.getElementById("download");
  var fields = ("count day disconnectPending done drafts duration end events extra face fixed " +
    "format history journal left localSelected pet pixelDefaultApplied quote quoteStep " +
    "rest reviews rotation sun tasks theme tomorrow view wallpaper quotePick nowIndex " +
    "step0 step1 step2 step3 keepGoing captures restartDay slot dial digits hide myQuotes wallpapers pins cardSources awake solar").split(" ");
  function prepare() {
    var raw, desk;
    try {
      raw = localStorage.getItem("desk");
    } catch (error) {
      result.textContent = "Browser storage is unavailable. Keep the original profile.";
      return;
    }
    if (raw === null) {
      result.textContent = "No desk at this address in this browser. Check the original address and profile.";
      return;
    }
    try {
      desk = JSON.parse(raw, function (key, value) {
        // A legacy desk never owns credentials, including inside a draft.
        if (/token|secret|password|cookie|credential|pairing|authorization|session|api[_-]?key/i.test(key)) {
          throw new Error("Unknown record");
        }
        return value;
      });
      if (!desk || !Array.isArray(desk.tasks) || desk.tasks.length !== 4 ||
          !desk.tasks.every(function (item) { return typeof item === "string"; }) ||
          typeof desk.day !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(desk.day) ||
          Object.keys(desk).some(function (key) { return fields.indexOf(key) === -1; })) {
        throw new Error("Unknown record");
      }
    } catch (error) {
      result.textContent = "Unrecognized saved desk. Keep the original data for recovery.";
      return;
    }
    result.textContent = "Saved day " + desk.day + " · " +
      desk.tasks.filter(Boolean).length + " priorities · " +
      Object.keys(desk.journal || {}).length + " journal entries";
    return raw;
  }

  function attach(raw) {
    if (!("download" in link)) throw new Error("Download unavailable");
    link.href = URL.createObjectURL(new Blob([raw], {type: "application/json"}));
  }

  var unavailable = "File export is unavailable. Keep this tab open and preserve browser data.";
  if (result && link) {
    // Standalone recovery does not depend on the dashboard booting successfully.
    var saved = prepare();
    if (!saved) return;
    try {
      attach(saved);
      link.hidden = false;
    } catch (error) {
      document.getElementById("help").textContent = unavailable;
    }
    return;
  }

  var panel = document.getElementById("themes");
  if (!panel) return;
  var button = document.createElement("button");
  button.id = "backupDesk";
  button.textContent = "Back up this desk";
  button.style.minHeight = "48px";
  result = document.createElement("p");
  result.id = "backupStatus";
  result.setAttribute("role", "status");
  link = document.createElement("a");
  link.hidden = true;
  link.setAttribute("download", "pixel-companion-desk.json");
  panel.appendChild(button);
  panel.appendChild(result);
  panel.appendChild(link);

  button.onclick = function () {
    var raw = prepare();
    if (!raw) return;
    if (!window.confirm(result.textContent +
        "\n\nDownload the last saved copy? It may contain private notes, drafts and events. Keep the file private.")) return;
    try {
      attach(raw);
      var url = link.href;
      window.setTimeout(function () { URL.revokeObjectURL(url); }, 60000);
      link.click();
      link.removeAttribute("href");
      result.textContent = "Check Downloads for pixel-companion-desk.json. Keep this tab open until you verify the file.";
    } catch (error) {
      result.textContent = unavailable;
    }
  };
}());
