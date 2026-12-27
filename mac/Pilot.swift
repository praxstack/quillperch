import AppKit
import WebKit
import ServiceManagement
import UniformTypeIdentifiers

// The pilot is a local desk, independent of the hosted calendar companion.
final class Pilot: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
    let loginControl = LoginControl(service: SystemLogin())
    lazy var loginItem = NSMenuItem(title: "Open at Login…", action: #selector(configureLogin), keyEquivalent: "")
    lazy var calendars = Calendars { [weak self] in
        self?.desk.map { $0.deletingLastPathComponent().appendingPathComponent("control.sock").path }
    }
    lazy var pairKindle = PairKindle { [weak self] in
        self?.desk.map { $0.deletingLastPathComponent().appendingPathComponent("control.sock").path }
    }
    var receiving: Process?
    var receivePipe: Pipe?
    var activeSources = Set<String>()
    let calendarReads = DispatchQueue(label: "desk.calendar")
    let timerReads = DispatchQueue(label: "desk.timer")
    let sourceReplies = DispatchQueue(label: "desk.source-replies")
    let receiveStatus = NSMenuItem(title: "Sharing off", action: nil, keyEquivalent: "")
    var deskPort: Int?
    let smoke = CommandLine.arguments.contains("--smoke-test") || CommandLine.arguments.contains("--smoke-recovery")
    let smokeRecovery = CommandLine.arguments.contains("--smoke-recovery")
    let manager = FileManager.default
    let process = Process()
    let control = Pipe()
    let output = Pipe()
    var window: NSWindow!
    var stage: DeviceStage!
    var deskView = DeskView.desk
    var reported = false
    // The rotation the wide window was last given its shape for.
    var shapedFor = DeskRotation.portrait
    var smokeMenu: NSMenu?
    lazy var look = LookChoice(saved: smoke ? nil : .standard)
    var web: WKWebView!
    var fixture: URL?
    var recovery: Recovery!
    var desk: URL!
    var loaded = false
    var stopping = false
    var tested = false
    var closingPrompt: UUID?
    var closeAlert: NSAlert?
    var quitRequest: QuitRequest?
    let started = Date()
    // This copy was started because the one before it lost its desk server.
    let afterStop = CommandLine.arguments.contains("--after-stop")
    var pageRetries = 0
    var revived = false
    var controlLost = false

    func fail(_ reason: String) {
        guard !stopping else { return }
        stopping = true
        if smoke {
            FileHandle.standardError.write(Data((reason + "\n").utf8))
        } else {
            // The app may have been hidden for days. An alert nobody sees helps nobody.
            NSApp.activate(ignoringOtherApps: true)
            let alert = NSAlert()
            alert.messageText = loaded ? "Quillperch stopped" : "Could not open Quillperch"
            alert.informativeText = reason
            alert.runModal()
        }
        finish(false)
    }

    // The desk server ended by itself after the desk had been running. The
    // app used to show a start-up error, often behind other windows, and quit.
    // The Kindle then got nothing until someone noticed. Start once more
    // without asking. A copy started this way does not start another.
    func serverStopped() {
        let stopped = "The desk on this Mac stopped by itself and could not be started again. Open Quillperch once more. Everything you saved is kept."
        guard loaded, !smoke, !afterStop, quitRequest == nil, Date().timeIntervalSince(started) > 60 else {
            fail(loaded ? stopped : "The local server stopped. Check that another Quillperch is not running and that nothing else uses port 8788. Preserve both storage files if the problem persists.")
            return
        }
        let again = Process()
        again.executableURL = URL(fileURLWithPath: "/usr/bin/open")
        // The new copy opens the desk that was running, without the desk picker.
        again.arguments = ["-n", Bundle.main.bundleURL.path, "--args", "--after-stop", "--desk", desk.path]
        guard (try? again.run()) != nil else { fail(stopped); return }
        again.waitUntilExit()
        guard again.terminationStatus == 0 else { fail(stopped); return }
        finish(false)
    }

    // The desk a copy started with --after-stop goes back to. Only the
    // original desk or one of its restored copies is taken from the arguments.
    func deskAfterStop(_ original: URL) -> URL? {
        let args = CommandLine.arguments
        guard afterStop, let at = args.firstIndex(of: "--desk"), at + 1 < args.count else { return nil }
        let asked = URL(fileURLWithPath: args[at + 1]).standardizedFileURL
        if asked.path == original.standardizedFileURL.path { return original }
        guard asked.deletingLastPathComponent().path == original.deletingLastPathComponent().standardizedFileURL.path,
              asked.lastPathComponent.hasPrefix("Restored "),
              let details = try? asked.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey]),
              details.isDirectory == true, details.isSymbolicLink == false else { return nil }
        return asked
    }

    func finish(_ ok: Bool) {
        stopping = true
        if !smoke { calendars.stop() }
        stopReceiving()
        try? control.fileHandleForWriting.close()
        if process.isRunning {
            let child = process
            DispatchQueue.global().asyncAfter(deadline: .now() + 7) {
                if child.isRunning { child.terminate() }
            }
            // A pending logout must never block the main thread in waitUntilExit.
            if quitRequest == nil { process.waitUntilExit() }
        }
        if let dir = fixture { try? manager.removeItem(at: dir) }
        if smoke {
            if ok {
                print(smokeRecovery ? "Native WebKit opened read-only recovery and exited" :
                    "Native WebKit saved, rotated, reloaded, restored, salvaged a damaged copy and exited")
            }
            exit(ok ? 0 : 1)
        }
        if let quitRequest { quitRequest.answer(ok) }
        else { NSApp.terminate(nil) }
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        do {
            guard let helper = Bundle.main.url(forAuxiliaryExecutable: "desk-server") else {
                fail("Missing bundled server."); return
            }
            // Run from a review image without opening or creating a personal desk.
            if !smoke && Recovery.isReviewImage(Bundle.main.bundleURL) {
                Recovery(root: manager.temporaryDirectory, helper: helper).reviewImage()
                finish(true)
                return
            }
            let root: URL
            if smoke {
                // Foundation presents the /var alias. The helper accepts only
                // real paths for the disposable private identity directory.
                guard let tmp = realpath(manager.temporaryDirectory.path, nil) else { throw TransferError.failed }
                defer { free(tmp) }
                // Leave room for control.sock inside macOS's 103-byte socket path.
                let name = String(UUID().uuidString.prefix(20))
                root = URL(fileURLWithPath: String(cString: tmp)).appendingPathComponent(name)
                try manager.createDirectory(at: root, withIntermediateDirectories: false,
                                            attributes: [.posixPermissions: 0o700])
                fixture = root
            } else {
                let support = try manager.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                              appropriateFor: nil, create: true)
                root = support.appendingPathComponent("Pixel Companion Pilot")
                try manager.createDirectory(at: root, withIntermediateDirectories: true,
                                            attributes: [.posixPermissions: 0o700])
                // A folder restored from a backup or copied from another Mac can
                // be open to others. The control socket refuses to work there.
                try manager.setAttributes([.posixPermissions: 0o700], ofItemAtPath: root.path)
            }
            recovery = Recovery(root: root, helper: helper)
            if smoke && !smokeRecovery { try recovery.testConnectionSetup() }
            if smokeRecovery {
                guard fixture == root else { throw TransferError.failed }
                let seed = Process()
                seed.executableURL = helper
                seed.arguments = ["-supervised", "-isolated-port", "-create", "-store", recovery.original.path]
                seed.standardInput = FileHandle.nullDevice
                seed.standardOutput = Pipe()
                seed.standardError = FileHandle.nullDevice
                try seed.run()
                seed.waitUntilExit()
                guard seed.terminationStatus == 0 else { throw TransferError.failed }
                try Data("synthetic damage".utf8).write(to: recovery.original.appendingPathComponent("state.B"))
            }
            var selection: (URL, Bool)?
            if smoke { selection = (recovery.original, !smokeRecovery) }
            else if let again = deskAfterStop(recovery.original) { selection = (again, false) }
            else { selection = try recovery.chooseDesk() }
            guard let (store,create) = selection else { finish(true); return }
            desk = store
            process.executableURL = helper
            process.arguments = ["-supervised", "-recovery-ui", "-control", root.appendingPathComponent("control.sock").path, "-store", store.path] + (create ? ["-create"] : [])
            if smoke { process.arguments?.append("-isolated-port") }
            // Enrollment is external to the browser. A linked helper always
            // starts paused, including after a restore or process restart.
            let link = root.appendingPathComponent("Link")
            let candidate = link.appendingPathComponent("candidate")
            if !smoke && manager.fileExists(atPath: candidate.path) {
                process.arguments?.append(contentsOf: ["-peer-home", link.path, "-mac-address-file", candidate.path])
            }
            // Paired with a Kindle by code or by pair_reader.py: share changes while open.
            let sync = root.appendingPathComponent("Sync")
            if !smoke && manager.fileExists(atPath: sync.appendingPathComponent("peer.pem").path) {
                process.arguments?.append(contentsOf: ["-sync-home", sync.path])
            }
            process.standardInput = control
            process.standardOutput = output
            process.standardError = FileHandle.nullDevice
            process.terminationHandler = { [weak self] child in
                DispatchQueue.main.async {
                    guard let self = self, !self.stopping else { return }
                    if child.terminationStatus == 0 && self.loaded {
                        self.finish(!self.smoke || self.tested)
                    } else {
                        self.serverStopped()
                    }
                }
            }
            try process.run()
            Task { @MainActor in
                do {
                    for try await line in output.fileHandleForReading.bytes.lines {
                        if stopping { return }
                        if deskPort == nil { open(line) }
                        else if line == "close" { closeDesk() }
                        else if line == "control failed" { controlFailed() }
                        else if line.hasPrefix("calendar ") || line.hasPrefix("reminders ") { calendar(line) }
                        else if line.hasPrefix("snapshot ") { snapshot(String(line.dropFirst(9))) }
                    }
                } catch { fail("Could not read the desk server's requests.") }
            }
            // The self-test runs every step inside this limit, so it gets longer.
            DispatchQueue.main.asyncAfter(deadline: .now() + (smoke ? 45 : 20)) { [weak self] in
                guard let self = self, !self.stopping else { return }
                if !self.loaded || self.smoke { self.fail("The offline desk did not finish startup.") }
            }
        } catch { fail("Cannot start the local pilot. Check storage and app permissions.") }
    }

    private func makeMenu() -> NSMenu {
        let menu = NSMenu()
        let appItem = menu.addItem(withTitle: "Quillperch", action: nil, keyEquivalent: "")
        let appMenu = NSMenu()
        appMenu.delegate = self
        appMenu.addItem(withTitle: "About Quillperch", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "").target = NSApp
        loginItem.target = self
        appMenu.addItem(loginItem)
        appMenu.addItem(withTitle: "Calendars…", action: #selector(Calendars.show), keyEquivalent: "").target = calendars
        appMenu.addItem(withTitle: "Pair a Kindle…", action: #selector(PairKindle.show), keyEquivalent: "").target = pairKindle
        menuNeedsUpdate(appMenu)
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: "Hide Quillperch", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h").target = NSApp
        appMenu.addItem(withTitle: "Quit Quillperch", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appItem.submenu = appMenu
        let fileItem = menu.addItem(withTitle: "File", action: nil, keyEquivalent: "")
        let files = NSMenu(title: "File")
        files.addItem(withTitle: "Save Desk Picture…", action: #selector(saveDeskPicture), keyEquivalent: "").target = self
        files.addItem(withTitle: "Save Kindle Screenshot…", action: #selector(saveKindlePicture), keyEquivalent: "").target = self
        files.addItem(.separator())
        files.addItem(withTitle: "Back Up Desk…", action: #selector(saveBackup), keyEquivalent: "s").target = self
        files.addItem(withTitle: "Check Backup…", action: #selector(checkBackup), keyEquivalent: "").target = self
        files.addItem(withTitle: "Recover Desk Folder…", action: #selector(recoverFolder), keyEquivalent: "").target = self
        files.addItem(withTitle: "Restore as New Desk…", action: #selector(restoreBackup), keyEquivalent: "o").target = self
        files.addItem(.separator())
        files.addItem(withTitle: "Back Up Reader Folder…", action: #selector(backupReader), keyEquivalent: "").target = self
        files.addItem(withTitle: "Create Empty Reader Copy…", action: #selector(createEmptyReaderCopy), keyEquivalent: "").target = self
        files.addItem(withTitle: "Create Reader Copy from Backup…", action: #selector(createReaderCopy), keyEquivalent: "").target = self
        fileItem.submenu = files
        let editItem = menu.addItem(withTitle: "Edit", action: nil, keyEquivalent: "")
        let edits = NSMenu(title: "Edit")
        for (name, shortcut, selector) in [("Undo","z","undo:"),("Cut","x","cut:"),("Copy","c","copy:"),("Paste","v","paste:"),("Select All","a","selectAll:")] {
            edits.addItem(withTitle: name, action: NSSelectorFromString(selector), keyEquivalent: shortcut)
        }
        editItem.submenu = edits
        addView(to: menu)
        addConnections(to: menu)
        let windowItem = menu.addItem(withTitle: "Window", action: nil, keyEquivalent: "")
        let windows = NSMenu(title: "Window")
        windows.addItem(withTitle: "Show Desk", action: #selector(showDesk), keyEquivalent: "0").target = self
        windows.addItem(.separator())
        windows.addItem(withTitle: "Close", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
        windows.addItem(withTitle: "Minimize", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        windowItem.submenu = windows
        return menu
    }

    // The desk itself works without its control socket, so this was silent.
    private func controlFailed() {
        if smoke { fail("The control socket could not open."); return }
        guard loaded else { controlLost = true; return }
        NSApp.activate(ignoringOtherApps: true)
        transferNotice("Part of Quillperch could not start",
            "The desk works and saves. Calendars, reminders, Pair a Kindle, desk pictures and the pixel command do not. Quit Quillperch and open it again. If this comes back, the path to your home folder may be too long for macOS.")
    }

    private var socketPath: String {
        desk.deletingLastPathComponent().appendingPathComponent("control.sock").path
    }

    private func calendar(_ line: String) {
        let parts = line.split(separator: " ")
        guard parts.count == 3, parts[1].count == 48, parts[1].allSatisfy({ $0.isHexDigit }),
              let data = Data(base64Encoded: String(parts[2])), data.count <= 4096,
              let args = try? JSONDecoder().decode([String: String].self, from: data),
              let action = args["action"], let ms = Double(args["until"] ?? "") else { return }
        let file = socketPath, path = "/" + String(parts[0]) + "/" + String(parts[1])
        func reply(_ result: [String: Any]) {
            let body = (try? JSONSerialization.data(withJSONObject: result)) ?? Data()
            DispatchQueue.global().async {
                _ = DeskSocket.put(path, body.count <= 1 << 20 ? body : Data(), socket: file)
            }
        }
        guard loaded, !smoke else { reply(["error": "busy"]); return }
        if parts[0] == "reminders" {
            Reminders.command(action, target: args["target"] ?? "",
                              until: Date(timeIntervalSince1970: ms / 1000), reply: reply)
            return
        }
        calendars.command(action, target: args["target"] ?? "",
                          until: Date(timeIntervalSince1970: ms / 1000), reply: reply)
    }

    // WebKit renders its own page even in a hidden window. Return the PNG to
    // the outstanding request only, without ever putting it on the web server.
    private func snapshot(_ id: String) {
        let file = socketPath
        func reply(_ png: Data) {
            DispatchQueue.global().async {
                _ = DeskSocket.put("/snapshot/" + id, png, socket: file)
            }
        }
        guard loaded, !web.isLoading else { reply(Data()); return }
        web.takeSnapshot(with: nil) { image, _ in
            guard let tiff = image?.tiffRepresentation,
                  let bitmap = NSBitmapImageRep(data: tiff),
                  let png = bitmap.representation(using: .png, properties: [:]) else {
                reply(Data()); return
            }
            reply(png)
        }
    }

    @objc func saveDeskPicture() { savePicture(kindle: false) }
    @objc func saveKindlePicture() { savePicture(kindle: true) }

    private func savePicture(kindle: Bool) {
        guard let tool = Bundle.main.url(forAuxiliaryExecutable: "pixel") else {
            failPicture("The bundled pixel tool is missing."); return
        }
        let job = Process(), pipe = Pipe()
        job.executableURL = tool
        job.arguments = ["--socket", socketPath] + (kindle ? ["kindle", "screenshot", "--open"] : ["screenshot"])
        if let fixture { job.arguments?.append(fixture.appendingPathComponent("desk.png").path) }
        job.standardOutput = pipe
        job.standardError = pipe
        job.standardInput = FileHandle.nullDevice
        job.terminationHandler = { child in
            let line = String(decoding: pipe.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
                .trimmingCharacters(in: .whitespacesAndNewlines)
            DispatchQueue.main.async {
                guard !self.stopping else { return }
                guard child.terminationStatus == 0 else { self.failPicture(line); return }
                if self.smoke {
                    guard let image = NSImage(contentsOfFile: line), image.size.width > 0 else {
                        self.fail("Hidden desk snapshot failed."); return
                    }
                    print("Hidden WebKit snapshot saved through pixel and the private socket")
                    self.checkHiding()
                } else if !kindle {
                    NSWorkspace.shared.open(URL(fileURLWithPath: line))
                }
            }
        }
        do {
            try job.run()
            DispatchQueue.global().asyncAfter(deadline: .now() + 30) {
                if job.isRunning { job.terminate() }
            }
        } catch { failPicture("Could not run the bundled pixel tool.") }
    }

    private func failPicture(_ reason: String) {
        if smoke { fail(reason) }
        else {
            let saved = reason.contains("was saved but")
            transferNotice(saved ? "Picture saved, but not opened" : "Could not save the picture", reason)
        }
    }

    func open(_ raw: String) {
        guard !stopping, raw.range(of: "^http://127[.]0[.]0[.]1:[0-9]{1,5}/#[0-9a-f]{48}$", options: .regularExpression) != nil,
              let url = URL(string: raw), let port = url.port, (1...65535).contains(port), smoke || port == 8788 else { fail("The local server did not start."); return }
        deskPort = port
        let config = WKWebViewConfiguration()
        config.userContentController.add(self, name: "layout")
        config.userContentController.add(self, name: "notesFolder")
        config.websiteDataStore = .nonPersistent()
        // The page starts in the layout this Mac last used. The desk never stores it.
        config.userContentController.addUserScript(WKUserScript(
            source: look.script,
            injectionTime: .atDocumentStart, forMainFrameOnly: true))
        let size = NSRect(origin: .zero, size: look.size(for: look.layout))
        web = WKWebView(frame: size, configuration: config)
        followTransparency()
        web.navigationDelegate = self
        web.uiDelegate = self
        stage = DeviceStage(web: web, frame: size)
        stage.layout = look.layout
        stage.upright = look.upright
        window = NSWindow(contentRect: size, styleMask: [.titled,.closable,.miniaturizable,.resizable], backing: .buffered, defer: false)
        window.contentMinSize = look.layout.minimum
        window.isReleasedWhenClosed = false
        window.delegate = self
        window.title = desk == recovery.original ? "Quillperch" : "Quillperch · " + desk.lastPathComponent
        window.contentView = stage
        let menu = makeMenu()
        if smoke {
            smokeMenu = menu
            guard let appMenu = menu.items.first?.submenu,
                  let fileMenu = menu.item(withTitle: "File")?.submenu else {
                fail("Application menus are missing.")
                return
            }
            guard let fixture, Self.checkChoices(fixture) else { fail("Window choices failed."); return }
            guard appMenu.item(withTitle: "Calendars…")?.target === calendars, Calendars.check() else { fail("Calendar controls failed."); return }
            guard appMenu.item(withTitle: "Pair a Kindle…")?.target === pairKindle else { fail("Pairing control is missing."); return }
            do { try checkConnectionControls() }
            catch { fail("Connection controls or fingerprint layout failed."); return }
            appMenu.update()
            guard menu.item(withTitle: "Connections")?.submenu?.items.count == 6, appMenu.delegate === self else { fail("Missing login status delegate."); return }
            guard loginItem.menu === appMenu, loginItem.target === self,
                  loginItem.action == #selector(configureLogin),
                  loginItem.title == "Open at Login (\(loginControl.state.label))…",
                  fileMenu.item(withTitle: "Save Desk Picture…")?.action == #selector(saveDeskPicture),
                  fileMenu.item(withTitle: "Save Kindle Screenshot…")?.action == #selector(saveKindlePicture),
                  fileMenu.item(withTitle: "Check Backup…")?.action == #selector(checkBackup),
                  fileMenu.item(withTitle: "Back Up Reader Folder…")?.action == #selector(backupReader),
                  fileMenu.item(withTitle: "Create Empty Reader Copy…")?.action == #selector(createEmptyReaderCopy),
                  fileMenu.item(withTitle: "Create Reader Copy from Backup…")?.action == #selector(createReaderCopy) else {
                fail("Startup or reader transfer controls are missing.")
                return
            }
            print("Application menu status and reader transfer actions verified")
        } else {
            NSApp.mainMenu = menu
            if let available = NSScreen.main?.visibleFrame.height, available < window.frame.height {
                window.setFrame(NSRect(x: 0,y: 0,width: window.frame.width,height: available), display: true)
            }
            // An older version saved a wide window. Start the new layout at its own size.
            if look.firstRun || !window.setFrameUsingName(look.frameName) { window.center() }
            look.layout = look.layout
            window.setFrameAutosaveName(look.frameName)
            window.makeKeyAndOrderFront(nil)
        }
        web.load(URLRequest(url: url))
    }

    // The page reports its layout, view and rotation. Only this window can change.
    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard !stopping, message.frameInfo.isMainFrame,
              message.frameInfo.request.url?.host == "127.0.0.1",
              message.frameInfo.request.url?.port == deskPort,
              let value = message.body as? [String: String] else { return }
        if message.name == "notesFolder", let request = value["request"] {
            let panel = NSOpenPanel()
            panel.canChooseFiles = false
            panel.canChooseDirectories = true
            panel.allowsMultipleSelection = false
            panel.prompt = "Choose folder"
            if let path = value["folder"], !path.isEmpty {
                panel.directoryURL = URL(fileURLWithPath: path, isDirectory: true)
            }
            panel.beginSheetModal(for: window) { [weak self] response in
                guard response == .OK, let path = panel.url?.path else { return }
                self?.web.callAsyncJavaScript("window.notesFolderChosen(request, path, display)",
                    arguments: ["request": request, "path": path, "display": (path as NSString).abbreviatingWithTildeInPath],
                    in: nil, in: .page, completionHandler: nil)
            }
            return
        }
        guard message.name == "layout",
              let layout = DeskLayout(rawValue: value["layout"] ?? ""),
              let rotation = DeskRotation(rawValue: value["rotation"] ?? ""),
              let view = DeskView(rawValue: value["view"] ?? "") else { return }
        show(layout: layout, rotation: rotation, view: view, chosen: value["chosen"] == "yes")
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        let allowed = url?.scheme == "http" && url?.host == "127.0.0.1" && deskPort != nil && url?.port == deskPort && url?.user == nil && url?.password == nil && url?.query == nil && url?.path == "/"
        decisionHandler(allowed ? .allow : .cancel)
    }

    // WebKit leaves the file dialog to the app. The page asks only for a picture.
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        guard !stopping, frame.isMainFrame, frame.request.url?.port == deskPort else {
            completionHandler(nil); return
        }
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.image]
        panel.allowsMultipleSelection = false
        panel.message = "Choose a picture. The desk keeps a small grayscale copy."
        panel.beginSheetModal(for: window) { completionHandler($0 == .OK ? panel.urls : nil) }
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        checkReady()
    }

    // The page's own process can die while the app runs for weeks, and WebKit
    // does not start it again. The window stayed blank, the red button no
    // longer hid it, and the only way out said it would discard changes.
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { reloadPage() }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { reloadPage(after: error) }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { reloadPage(after: error) }

    func reloadPage(after error: Error? = nil) {
        // A load replaced by another one also ends in an error. It needs no retry.
        // So does a navigation the app's own policy refused (WebKit's code 102).
        if let error = error as NSError?, (error.domain == NSURLErrorDomain && error.code == NSURLErrorCancelled) ||
            (error.domain == "WebKitErrorDomain" && error.code == 102) { return }
        // Before the first load, the start-up limit decides.
        guard !stopping, loaded, process.isRunning else { return }
        pageRetries += 1
        let wait = min(8, 0.25 * pow(2, Double(pageRetries - 1)))
        DispatchQueue.main.asyncAfter(deadline: .now() + wait) { [weak self] in
            guard let self, !self.stopping, self.process.isRunning, let port = self.deskPort else { return }
            // The session cookie lets the page back in without a new launch address.
            if self.web.reload() == nil, let home = URL(string: "http://127.0.0.1:\(port)/") {
                self.web.load(URLRequest(url: home))
            }
        }
    }

    func checkReady() {
        if stopping { return }
        web.evaluateJavaScript("!!document.getElementById('recoveryExit') || window.readerDesk && (window.readerDesk.blocked() || (!document.getElementById('frame').hidden && document.getElementById('connect').textContent==='Saved here'))") { [weak self] value, _ in
            guard let self = self, !self.stopping else { return }
            if value as? Bool != true {
                DispatchQueue.main.asyncAfter(deadline: .now()+0.15) { self.checkReady() }
                return
            }
            if !self.smoke && !self.loaded { self.calendars.start() }
            self.loaded = true
            self.pageRetries = 0
            if self.controlLost {
                self.controlLost = false
                self.controlFailed()
            }
            if !self.smoke || self.revived { return }
            if self.smokeRecovery {
                self.web.evaluateJavaScript("!window.readerDesk && document.querySelector('#recovery h1').textContent === 'One copy is readable'") { result, _ in
                    guard result as? Bool == true else { self.fail("Native recovery screen failed."); return }
                    self.tested = true
                    self.closeDesk()
                }
                return
            }
            if self.tested {
                self.web.evaluateJavaScript("readerDesk.readyForBackup() && state.tasks[0]==='Native test' && state.rotation==='right' && document.body.dataset.layout==='wide' && document.querySelector('#hero canvas') && document.getElementById('hero').getBoundingClientRect().left > document.getElementById('work').getBoundingClientRect().left && document.getElementById('frame').scrollHeight <= innerHeight") { result, _ in
                    if result as? Bool == true {
                        do {
                            try self.recovery.verifyRoundTrip(self.desk)
                            self.saveDeskPicture()
                        } catch { self.fail("Native backup verification failed.") }
                    }
                    else { self.fail("Native reload lost the test state.") }
                }
            } else {
                self.tested = true
                self.web.evaluateJavaScript("state.tasks[0]='Native test';save();rows();tick()") { _, error in
                    if error != nil { self.fail("Native edit failed."); return }
                    self.checkLayouts()
                }
            }
        }
    }

    func waitForSave() {
        web.evaluateJavaScript("document.getElementById('connect').textContent==='Saved here'") { [weak self] value, _ in
            guard let self = self, !self.stopping else { return }
            if value as? Bool == true { self.web.reload() }
            else { DispatchQueue.main.asyncAfter(deadline: .now()+0.15) { self.waitForSave() } }
        }
    }

    // Closing the window only hides it. The desk keeps sharing with the Kindle
    // and answering the pixel command until Quit or Exit desk.
    func windowShouldClose(_ sender: NSWindow) -> Bool {
        if stopping { return true }
        guard closingPrompt == nil else { return false }
        web.evaluateJavaScript("document.getElementById('recoveryExit') ? 'recovery' : window.readerDesk ? document.getElementById('connect').textContent : ''") { [weak self] value, _ in
            guard let self, !self.stopping, self.closingPrompt == nil, self.quitRequest == nil else { return }
            switch value as? String {
            case "Saved here": self.window.orderOut(nil)
            // A save is still on its way. Stay in sight, so a failure is too.
            case let words? where words.hasPrefix("Saving"): NSSound.beep()
            default: self.closeDesk()
            }
        }
        return false
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        // Another window, such as Calendars, may be the visible one.
        if !stopping, let window, !window.isVisible { window.makeKeyAndOrderFront(nil) }
        return true
    }

    // The Dock icon was the only way back to a hidden window.
    @objc func showDesk() {
        guard !stopping, let window else { return }
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
    }

    // Command-Tab to an app without a window looks like a broken app.
    func applicationDidBecomeActive(_ notification: Notification) {
        guard loaded, !smoke, !NSApp.windows.contains(where: { ($0.isVisible || $0.isMiniaturized) && $0.canBecomeKey }) else { return }
        showDesk()
    }

    // The test app has no Dock icon, so ask the same methods directly.
    private func checkHiding() {
        window.setFrameOrigin(NSPoint(x: -20000, y: -20000))
        window.orderFront(nil)
        _ = windowShouldClose(window)
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
            guard !self.stopping, self.process.isRunning, !self.window.isVisible else { self.fail("Closing the window stopped the desk."); return }
            _ = self.applicationShouldHandleReopen(NSApp, hasVisibleWindows: false)
            guard self.window.isVisible else { self.fail("The hidden window did not return."); return }
            self.window.orderOut(nil)
            guard let item = self.smokeMenu?.item(withTitle: "Window")?.submenu?.item(withTitle: "Show Desk"),
                  item.keyEquivalent == "0", let action = item.action,
                  NSApp.sendAction(action, to: item.target, from: item), self.window.isVisible else {
                self.fail("The Window menu did not bring the desk back."); return
            }
            self.window.orderOut(nil)
            print("Closing the window kept the desk running")
            self.checkRevival()
        }
    }

    // Kill the page's process, as a crash would, and require the desk back.
    private func checkRevival() {
        revived = true
        let key = "_webProcessIdentifier"
        guard web.responds(to: Selector(key)), let pid = web.value(forKey: key) as? Int32, pid > 0 else {
            fail("The page's process could not be found to test its return."); return
        }
        kill(pid, SIGKILL)
        let limit = Date().addingTimeInterval(15)
        func look() {
            guard !stopping else { return }
            web.evaluateJavaScript("!!window.readerDesk && document.getElementById('connect').textContent==='Saved here' && state.tasks[0]==='Native test'") { [weak self] value, _ in
                guard let self, !self.stopping else { return }
                if value as? Bool == true {
                    print("The page came back after its process died")
                    self.closeDesk()
                } else if Date() > limit {
                    self.fail("The desk page did not come back after its process died.")
                } else {
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) { look() }
                }
            }
        }
        look()
    }

    // Save, then stop the helper and quit.
    func closeDesk() {
        guard !stopping, closingPrompt == nil else { return }
        let attempt = UUID()
        closingPrompt = attempt
        web.evaluateJavaScript("""
            (function () {
              var recoveryExit = document.getElementById("recoveryExit");
              if (recoveryExit) { recoveryExit.click(); return true; }
              if (!window.readerDesk || document.getElementById("connect").textContent === "Unsaved") return false;
              document.getElementById("display").click();
              return true;
            })()
            """) { [weak self] value, _ in
            guard let self, !self.stopping, self.closingPrompt == attempt else { return }
            if value as? Bool == true {
                // Clicking Exit starts the save. The helper exits only after it drains.
                self.closingPrompt = nil
                // If it has not, the page is explaining why. Show it.
                DispatchQueue.main.asyncAfter(deadline: .now() + 10) { [weak self] in
                    guard let self, !self.stopping, !self.smoke, !self.window.isVisible else { return }
                    self.window.makeKeyAndOrderFront(nil)
                }
                return
            }
            if self.smoke { self.fail("Native close failed."); return }
            self.window.makeKeyAndOrderFront(nil)
            let alert = NSAlert()
            alert.messageText = "The desk could not confirm a save."
            alert.informativeText = "Keep the window open to retry. Closing now can discard unsaved changes."
            alert.addButton(withTitle: "Keep editing")
            alert.addButton(withTitle: "Discard unsaved changes and quit")
            self.closeAlert = alert
            alert.beginSheetModal(for: self.window) { [weak self] choice in
                guard let self, self.closingPrompt == attempt else { return }
                self.closingPrompt = nil
                self.closeAlert = nil
                if choice == .alertSecondButtonReturn { self.finish(true) }
                else { self.quitRequest?.answer(false) }
            }
        }
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if stopping { return .terminateNow }
        // Nothing is open yet, so nothing can be unsaved. Closing the pipe ends
        // the helper. Waiting here refused a log out during start-up.
        if window == nil {
            stopping = true
            try? control.fileHandleForWriting.close()
            return .terminateNow
        }
        if quitRequest == nil {
            quitRequest = QuitRequest { [weak self] quit in
                self?.quitRequest = nil
                self?.closingPrompt = nil
                if let sheet = self?.closeAlert?.window {
                    self?.closeAlert = nil
                    sheet.sheetParent?.endSheet(sheet)
                }
                // A save that ends after the answer must not close the desk.
                if !quit { self?.web.evaluateJavaScript("window.readerDesk && readerDesk.stay()") }
                sender.reply(toApplicationShouldTerminate: quit)
            }
            closeDesk()
        }
        return .terminateLater
    }
}
@main
struct PixelApplication {
    @MainActor static func main() {
        let args = CommandLine.arguments
        if args.count == 3 && args[1] == "--pixel-login" {
            guard let state = LoginControl(service: SystemLogin()).command(args[2]) else { exit(1) }
            print(state)
            return
        }
        let app = NSApplication.shared
        let delegate = Pilot()
        app.delegate = delegate
        app.setActivationPolicy(delegate.smoke ? .prohibited : .regular)
        withExtendedLifetime(delegate) { app.run() }
    }
}

extension Pilot: NSMenuDelegate {
    func menuNeedsUpdate(_ menu: NSMenu) {
        loginItem.title = "Open at Login (\(loginControl.state.label))…"
    }

    private func showLoginSettings() {
        guard #available(macOS 13.0, *) else { return }
        SMAppService.openSystemSettingsLoginItems()
    }

    @objc func configureLogin() {
        let current = loginControl.state
        let alert = NSAlert()
        switch current {
        case .install:
            transferNotice("Install Quillperch first", "Move the app to Applications and open that copy to manage login.")
            return
        case .unsupported:
            transferNotice("Open at Login needs macOS 13 or later", "You can still open the app yourself.")
            return
        case .unavailable:
            alert.messageText = "macOS could not find the login item"
            alert.informativeText = "Check Login Items in System Settings. You can still open Quillperch yourself."
            alert.addButton(withTitle: "Open Login Items")
            alert.addButton(withTitle: "Cancel")
            if alert.runModal() == .alertFirstButtonReturn { showLoginSettings() }
            return
        case .off:
            alert.messageText = "Open Quillperch when you log in?"
            alert.informativeText = "Your desk window will open on this Mac. Anyone at the screen may see your notes. Sync stays paused."
            alert.addButton(withTitle: "Open at Login")
        case .on:
            alert.messageText = "Stop opening Quillperch at login?"
            alert.informativeText = "This window stays open. You can launch the app from Applications at any time."
            alert.addButton(withTitle: "Turn Off")
        case .approval:
            alert.messageText = "Login requires your approval"
            alert.informativeText = "Allow Quillperch under Login Items in System Settings, or remove the request."
            alert.addButton(withTitle: "Open Login Items")
            alert.addButton(withTitle: "Remove Request")
        }
        alert.addButton(withTitle: "Cancel")
        let choice = alert.runModal()
        if current == .approval {
            if choice == .alertFirstButtonReturn { showLoginSettings(); return }
            guard choice == .alertSecondButtonReturn else { return }
        } else if choice != .alertFirstButtonReturn { return }

        guard loginControl.apply(from: current, enable: current == .off) else {
            transferNotice("Login change could not be confirmed", "Check Login Items in System Settings before trying again.")
            return
        }
        if loginControl.state == .approval {
            let prompt = NSAlert()
            prompt.messageText = "Allow Quillperch in Login Items"
            prompt.informativeText = "The app will open at login only after you approve it."
            prompt.addButton(withTitle: "Open Login Items")
            prompt.addButton(withTitle: "Later")
            if prompt.runModal() == .alertFirstButtonReturn { showLoginSettings() }
        }
    }
}
