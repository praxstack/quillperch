// Source text goes into text nodes only. Keep credentials out of draft forms.
function setupConnectors(send) {
  "use strict";
  var panel = el("connectorPanel"), generation = 0, query = "";
  var back = el("panel").querySelector("button"), home = back.onclick;
  var handlers = window.webkit && window.webkit.messageHandlers;
  var picker = handlers && handlers.notesFolder;
  var names = {
    calendars:"Calendars on this Mac", ics:"Calendar link", notes:"Obsidian or Markdown",
    highlights:"Kindle highlights",
    kitestring:"KiteString", reminders:"Apple Reminders", todoist:"Todoist",
    notion:"Notion", claude:"Claude Code", codex:"Codex"
  };
  panel.leave = function () {
    generation++;
    back.textContent = "‹ Back to desk";
    back.onclick = home;
  };
  var paths = {
    calendars: "M3 5h18v16H3zM3 10h18M8 3v5M16 3v5M7 14h3M14 14h3",
    ics: "M9 9l5-5a4 4 0 0 1 6 6l-5 5M15 15l-5 5a4 4 0 0 1-6-6l5-5M8 16l8-8",
    notes: "M4 3h16v13l-5 5H4zM14 21v-6h6M8 8h8M8 12h5",
    highlights: "M5 3h14v18l-7-5-7 5zM9 7h6M9 11h6",
    kitestring: "M3 9l12-6 6 12-12 3zM3 9l18 6M15 3L9 18l-4 3",
    reminders: "M4 5h2v2H4zM4 11h2v2H4zM4 17h2v2H4zM10 6h10M10 12h10M10 18h10",
    todoist: "M3 5l4 3 5-4M3 12l4 3 5-4M3 19l4 3 5-4M14 7h7M14 14h7M14 21h7",
    notion: "M3 3h18v18H3zM7 17V7l10 10V7",
    claude: "M12 2v20M2 12h20M5 5l14 14M5 19L19 5",
    codex: "M9 5l-7 7 7 7M15 5l7 7-7 7M14 3l-4 18"
  };
  function add(parent, tag, words, cls) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (words) n.textContent = screenText(words);
    return parent.appendChild(n);
  }
  function button(parent, words, click) {
    var n = add(parent, "button", words);
    n.type = "button";
    n.onclick = click;
    return n;
  }
  function icon(parent, id) {
    var ns = "http://www.w3.org/2000/svg", svg = document.createElementNS(ns, "svg");
    var line = document.createElementNS(ns, "path");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    line.setAttribute("d", paths[id]);
    svg.appendChild(line);
    parent.appendChild(svg);
  }
  function field(parent, label, type) {
    var n = add(add(parent, "label", label), "input");
    n.type = type;
    n.setAttribute("autocomplete", "off");
    n.setAttribute("autocapitalize", "off");
    n.setAttribute("spellcheck", "false");
    return n;
  }
  function age(last) {
    if (!last) return "Never";
    var minutes = Math.max(0, Math.floor((deskEpoch() / 1000 - last) / 60));
    if (minutes < 1) return "Just now";
    if (minutes < 60) return minutes + " min ago";
    if (minutes < 1440) return Math.floor(minutes / 60) + " h ago";
    return Math.floor(minutes / 1440) + " days ago";
  }
  function request(q, next, msg) {
    var version = ++generation;
    msg.textContent = "Checking…";
    send(q, function (code, reply) {
      if (version !== generation) return;
      if (code !== 200 || !reply) {
        msg.textContent = (reply && reply.error) || "Could not check now. Try again.";
        return;
      }
      msg.textContent = "";
      next(reply);
    });
  }
  function list() {
    panel.leave();
    panel.textContent = "";
    el("frame").scrollTop = 0;
    window.scrollTo(0, 0);
    var head = add(panel, "div", "", "connectorHead");
    add(head, "h1", "Connectors");
    var msg = add(panel, "p"), rows = add(panel, "div");
    msg.setAttribute("role", "status");
    function row(v, mac) {
      var line = add(rows, "div", "", "connectorRow");
      icon(line, v.id);
      var title = add(line, "div"), status = v.status || "";
      add(title, "strong", v.name);
      if (status === "Turned off by your organisation") {
        add(title, "small", status);
        return;
      }
      if (mac) {
        add(title, "small", v.about);
        button(line, status === "connected" ? "Manage" : status === "needs attention" ? "Fix" : "Connect",
          function () {
            request({action:"show", id:v.id}, function (data) { detail(data.connector); }, msg);
          });
      } else if (status) add(title, "small", status.charAt(0).toUpperCase() + status.slice(1));
      if (v.notice) add(title, "small", v.notice);
    }
    Object.keys(names).forEach(function (id) { row({id:id, name:names[id]}, false); });
    request({action:"list"}, function (reply) {
      if (reply.managed) msg.textContent = reply.managed;
      if (reply.mac) {
        var input = field(head, "Search connectors", "search");
        input.value = query;
        input.oninput = function () { query = input.value; draw(); };
      } else add(head, "p", "Connect these from the Mac app");
      function draw() {
        rows.textContent = "";
        var found = false;
        ["Connected", "Available", "Turned off"].forEach(function (group) {
          var heading = false;
          reply.connectors.forEach(function (v) {
            var headingForRow = v.status === "connected" ? "Connected" :
              v.status === "Turned off by your organisation" ? "Turned off" : "Available";
            if (headingForRow !== group ||
                (v.name + " " + (v.about || "")).toLowerCase().indexOf(query.toLowerCase().trim()) < 0) return;
            if (!heading && (group !== "Available" || found || reply.mac)) add(rows, "h2", group);
            heading = found = true;
            row(v, reply.mac);
          });
        });
        if (!found) add(rows, "p", "No matching connectors.");
      }
      draw();
    }, msg);
  }
  function detail(v, note) {
    panel.textContent = "";
    el("frame").scrollTop = 0;
    window.scrollTo(0, 0);
    back.textContent = "‹ Connectors";
    back.onclick = list;
    add(panel, "h1", v.name);
    add(panel, "p", v.about);
    var table = add(panel, "table");
    [["What it reads", v.read], ["What it changes", v.write]].forEach(function (pair) {
      var tr = add(table, "tr");
      add(tr, "th", pair[0]).setAttribute("scope", "row");
      add(tr, "td", pair[1]);
    });
    add(panel, "p", "What you connect also reaches your paired Kindle.");
    add(panel, "p", "Last sync · " + age(v.last));
    var msg = add(panel, "p", note || v.notice || (v.status === "needs attention" ? "Check access and your choices." : ""));
    msg.setAttribute("role", "status");
    function act(action, target, extra) {
      var q = extra || {};
      q.id = v.id;
      q.action = action;
      q.target = target || "";
      request(q, function (reply) {
        if (action === "remove" && !target) list();
        else detail(reply.connector, action !== "pick" ? "" : v.id === "highlights" ? "Added to your revision cards." : "Added to today’s priorities.");
      }, msg);
    }
    var account, name, box, folder;
    if (v.command) {
      add(panel, "p", "Run this command in Terminal to connect.");
      add(panel, "code", v.command);
      if (v.enabled) {
        add(panel, "p", "To disconnect, run this command.");
        add(panel, "code", v.remove);
      }
    }
    if (v.id === "calendars") button(panel, "Add an account", function () { act("account"); });
    var selectedFolder = v.target || v.suggestion || "", folderLabel, connect;
    function showFolder(path, display) {
      selectedFolder = path;
      folderLabel.textContent = "";
      if (path) {
        add(folderLabel, "strong", path.split("/").pop());
        add(folderLabel, "small", display || path);
      }
    }
    if (v.id === "notes") {
      folderLabel = add(panel, "p");
      showFolder(selectedFolder, v.path);
    }
    if (v.id === "notion") add(panel, "p", "Choose a database with a Date field and a Done checkbox.");
    (v.choices || []).forEach(function (choice) {
      if (v.id === "ics") {
        add(panel, "p", choice.name + " · " + age(choice.last));
        button(panel, "Remove link", function () { act("remove", choice.id); });
      } else if (v.id === "calendars") {
        if (choice.account !== account) add(panel, "h2", choice.account);
        account = choice.account;
        var tick = button(panel, (choice.shared ? "✓ " : "□ ") + choice.name, function () {
          act(choice.shared ? "unshare" : "share", choice.id);
        });
        tick.setAttribute("aria-pressed", String(!!choice.shared));
      } else {
        var selected = v.target === choice.id;
        button(panel, (selected ? "✓ " : "") + choice.name, function () {
          act("add", choice.id);
        }).setAttribute("aria-pressed", String(selected));
      }
    });
    if (v.items && v.items.length) {
      add(panel, "h2", v.id === "highlights" ? "Make a revision card" : "Choose a priority");
      v.items.forEach(function (item) {
        var most = v.id === "highlights" ? 120 : 56;
        var label = item.name.length > most ? item.name.slice(0,most - 1).replace(/[\uD800-\uDBFF]$/, "") + "…" : item.name;
        button(panel, label, function () { act("pick", item.id); });
      });
    }
    if (v.enabled && (v.id === "calendars" || v.id === "reminders") &&
        (v.status === "needs attention" || v.id === "calendars" && v.notice)) {
      button(panel, "Allow access", function () { act("add"); });
    }
    if (!v.command && (!v.enabled || v.id === "ics")) {
      if (v.id === "ics") name = field(panel, "Calendar name", "text");
      if (v.id === "notes") {
        if (picker) {
          button(panel, "Choose folder", function () {
            function choose(folder) {
              var id = String(++generation);
              window.notesFolderChosen = function (request, path, display) {
                if (request !== id || String(generation) !== id || !path) return;
                showFolder(path, display);
                connect.disabled = false;
              };
              picker.postMessage({request:id, folder:folder});
            }
            if (selectedFolder) choose(selectedFolder);
            else request({action:"suggest", id:"notes"}, function (reply) {
              choose(reply.connector.suggestion || "");
            }, msg);
          });
        } else {
          folder = field(panel, "Full folder path", "text");
          folder.value = selectedFolder;
        }
      }
      if (name || v.id === "notion" || v.id === "todoist") box = field(panel, name ? "Private link" : "Personal token", "password");
      connect = button(panel, v.enabled ? "Add link" : "Connect", function () {
        var q = {};
        if (name) q.name = name.value;
        if (v.id === "notes") q.folder = folder ? folder.value : selectedFolder;
        if (box) { q.secret = box.value; box.value = ""; }
        act("add", "", q);
      });
      if (v.id === "notes" && picker) connect.disabled = !selectedFolder;
    }
    if (v.id === "notes" && v.enabled) {
      button(panel, (v.weekly ? "✓ " : "□ ") + "Weekly note of what you did", function () {
        act("weekly", v.weekly ? "off" : "on");
      }).setAttribute("aria-pressed", String(!!v.weekly));
    }
    button(panel, "Check now", function () { act("check"); });
    if ((v.enabled || v.canRemove) && !v.command) button(panel, "Disconnect", function () { act("remove"); });
  }
  el("openConnectors").onclick = function () { page("connectorPanel"); query = ""; list(); };
}
