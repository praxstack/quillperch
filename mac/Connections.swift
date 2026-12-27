import AppKit
import SystemConfiguration

enum DeskRole: String {
  case sender = "reader"
  case receiver = "mac"
  var folder: String { self == .sender ? "Link" : "Receiver" }
  var label: String { self == .sender ? "Sender" : "Receiver" }
  var other: String { self == .sender ? "Receiver" : "Sender" }
  var oppositeAction: String {
    self == .sender ? "Share from This Mac" : "Connect This Desk to a Mac"
  }
}

extension Recovery {
  func home(_ role: DeskRole) -> URL { root.appendingPathComponent(role.folder) }

  @discardableResult
  func link(_ role: DeskRole, _ action: String, _ extra: [String] = []) throws -> Data {
    try run(["-link", action, "-role", role.rawValue, "-home", home(role).path] + extra)
  }

  func fingerprint(_ role: DeskRole, file: URL? = nil) throws -> String {
    let data = try link(role, "inspect", file.map { ["-public", $0.path] } ?? [])
    let value = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .newlines)
    guard value.count == 64, value.allSatisfy({ $0.isHexDigit }) else { throw TransferError.failed }
    return value
  }

  func exportCard(_ role: DeskRole, to folder: URL) throws -> URL {
    let path = folder.appendingPathComponent(
      "Pixel-\(role.label)-\(UUID().uuidString.prefix(8)).pem")
    try link(role, "public").write(to: path, options: .withoutOverwriting)
    return path
  }

  func senderNetwork(from previous: String? = nil, to next: String? = nil) throws -> String {
    let data: Data
    if let previous, let next {
      data = try link(.sender, "change-network", ["-previous", previous, "-bonjour", next])
    } else {
      data = try link(.sender, "network")
    }
    return String(decoding: data, as: UTF8.self).trimmingCharacters(in: .newlines)
  }

  // Only called inside the disposable native smoke fixture. No network access.
  func testConnectionSetup() throws {
    for role in [DeskRole.sender, .receiver] { try link(role, "create") }
    for role in [DeskRole.sender, .receiver] {
      let other: DeskRole = role == .sender ? .receiver : .sender
      let card = try exportCard(other, to: root)
      let expected = try fingerprint(other)
      guard try fingerprint(role, file: card) == expected else { throw TransferError.failed }
      try link(role, "enroll", ["-public", card.path, "-fingerprint", expected])
      try link(role, "paired")
    }
    let route = home(.sender).appendingPathComponent("candidate")
    try Data("bonjour:en99\n".utf8).write(to: route, options: .withoutOverwriting)
    try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: route.path)
    guard try senderNetwork() == "en99",
          (try? senderNetwork(from: "en99", to: "invalid-device")) == nil,
          try senderNetwork() == "en99" else { throw TransferError.failed }
    try link(.receiver, "revoke")
    guard (try? link(.receiver, "paired")) == nil else { throw TransferError.failed }
    print("Disposable Mac pairing, public card exchange and revocation passed")
  }
}

extension Pilot {
  private var hasSenderNetwork: Bool {
    manager.fileExists(atPath: recovery.home(.sender).appendingPathComponent("candidate").path)
  }

  func addConnections(to menu: NSMenu) {
    let group = NSMenu(title: "Connections")
    menu.addItem(withTitle: "Connections", action: nil, keyEquivalent: "").submenu = group
    group.addItem(receiveStatus)
    group.addItem(
      withTitle: hasSenderNetwork ? "Change Sender Network…" : "Connect This Desk to a Mac…", action: #selector(setupSender), keyEquivalent: ""
    ).target = self
    group.addItem(
      withTitle: "Share from This Mac…", action: #selector(setupReceiver), keyEquivalent: ""
    ).target = self
    group.addItem(withTitle: "Stop Sharing", action: #selector(stopReceiving), keyEquivalent: "")
      .target = self
    group.addItem(
      withTitle: "Show Received Backups", action: #selector(showReceived), keyEquivalent: ""
    ).target = self
    group.addItem(
      withTitle: "Revoke a Connection…", action: #selector(revokeConnection), keyEquivalent: ""
    ).target = self
  }

  func checkConnectionControls() throws {
    guard smoke, let menu = receiveStatus.menu,
          menu.item(withTitle: hasSenderNetwork ? "Change Sender Network…" : "Connect This Desk to a Mac…")?.action == #selector(setupSender),
          menu.item(withTitle: "Stop Sharing")?.action == #selector(stopReceiving),
          menu.item(withTitle: "Revoke a Connection…")?.action == #selector(revokeConnection)
    else { throw TransferError.failed }
    let controls = SourceControls()
    let panel = controls.view(NSPopUpButton(frame: NSRect(x: 0, y: 0, width: 305, height: 30)))
    let ticket = String(repeating: "a", count: 48)
    guard !controls.selection.enabled,
          controls.selection.arguments(received).isEmpty,
          controls.selection.query("timer " + ticket) == nil,
          panel.subviews.count == 4,
          panel.subviews.allSatisfy({ panel.bounds.contains($0.frame) && $0.fittingSize.width <= panel.bounds.width }),
          menu.item(withTitle: "Share from This Mac…")?.action == #selector(setupReceiver)
    else { throw TransferError.failed }
    controls.timer.state = .on
    let timerOnly = controls.selection
    guard timerOnly.arguments(received) == ["-timer"],
          timerOnly.query("timer " + ticket)?.1 == ticket,
          timerOnly.query("timer " + ticket + " extra") == nil,
          timerOnly.query("busy " + ticket) == nil,
          Sharing(calendar: true).arguments(received) == ["-calendar"],
          Sharing(backups: true).arguments(received) == ["-accept-backups", received.path],
          LocalSource.merge([[30,40],[10,20],[18,30],[60,70],[2,3]], from: 15, until: 66) == [[15,40],[60,66]]
    else { throw TransferError.failed }
    let reading = LocalSource.timer(Data(#"{"kind":"break-over","at":1120500,"title":"omitted"}"#.utf8), now: 1000)
    guard reading.count == 4, reading["kind"] as? String == "break",
          reading["remaining"] as? Int == 121,
          LocalSource.timer(Data("null".utf8), now: 1000)["status"] as? String == "idle",
          LocalSource.timer(nil, now: 1000)["status"] as? String == "unavailable",
          LocalSource.timer(Data(#"{"kind":"focus-done","at":1}"#.utf8), now: 1000)["status"] as? String == "unavailable"
    else { throw TransferError.failed }
    print("Native source consent, scope separation, merged times and synthetic alarms passed")
    let sample = String(repeating: "0123456789abcdef", count: 4)
    let label = cardView(sample)
    guard label.stringValue.filter({ !$0.isWhitespace }) == sample,
          label.stringValue.components(separatedBy: "\n").count == 4,
          label.frame.height >= 64, label.frame.width < 320
    else { throw TransferError.failed }
  }

  @objc func setupSender() { setup(.sender) }
  @objc func setupReceiver() { setup(.receiver) }

  private func cardView(_ value: String) -> NSTextField {
    let row = stride(from: 0, to: 64, by: 4).map { String(value.dropFirst($0).prefix(4)) }
    let text = stride(from: 0, to: 16, by: 4).map { row[$0..<($0 + 4)].joined(separator: "  ") }
      .joined(separator: "\n")
    let label = NSTextField(labelWithString: text)
    label.font = .monospacedSystemFont(ofSize: 16, weight: .medium)
    label.isSelectable = true
    label.maximumNumberOfLines = 4
    label.sizeToFit()
    return label
  }

  private func setup(_ role: DeskRole) {
    do {
      if role == .receiver && receiving != nil {
        transferNotice(
          "Receiver already started",
          "Check Connections for its status. Stop sharing before changing networks.")
        return
      }
      let home = recovery.home(role)
      if !manager.fileExists(atPath: home.path) {
        let intro = NSAlert()
        intro.messageText = "Set up this Mac as the \(role.label.lowercased())?"
        intro.informativeText =
          "This pilot connects two Macs. Kindle pairing is unavailable. Create a private identity here and trade public cards with the other Mac using a trusted drive. No sharing starts during pairing."
        intro.addButton(withTitle: "Create identity")
        intro.addButton(withTitle: "Cancel")
        guard intro.runModal() == .alertFirstButtonReturn else { return }
        try recovery.link(role, "create")
      }
      while true {
        let local = try recovery.fingerprint(role)
        let paired = manager.fileExists(atPath: home.appendingPathComponent("peer.pem").path)
        if paired { try recovery.link(role, "paired") }
        let step = NSAlert()
        step.messageText = "\(role.label) · \(paired ? "Paired locally" : "Exchange public cards")"
        step.informativeText =
          "This Mac’s fingerprint is below. On the other Mac, open Connections and choose \(role.oppositeAction). Export both cards, then import each on the opposite Mac. Compare every group on the two screens."
        let configured = paired && role == .sender && hasSenderNetwork
        if configured {
          step.messageText = "Change sender network"
          step.informativeText =
            "Keep your pairing and choose Wi-Fi or Ethernet. Pause sync first in Saved here. If only your IP address changed, keep the same adapter. This Mac’s fingerprint appears below."
        }
        step.accessoryView = cardView(local)
        step.addButton(withTitle: configured ? "Choose network…" : paired ? "Continue…" : "Export my card…")
        step.addButton(
          withTitle: paired ? "Export my card…" : "Import \(role.other.lowercased()) card…")
        step.addButton(withTitle: "Cancel")
        let choice = step.runModal()
        if choice == .alertThirdButtonReturn { return }
        if paired && choice == .alertFirstButtonReturn { break }
        if paired || choice == .alertFirstButtonReturn {
          let folder = NSOpenPanel()
          folder.canChooseFiles = false
          folder.canChooseDirectories = true
          folder.prompt = "Save public card"
          folder.message = "Select a trusted folder. Share only the exported .pem card."
          guard folder.runModal() == .OK, let url = folder.url else { return }
          let saved = try recovery.exportCard(role, to: url)
          transferNotice(
            "Public card saved",
            saved.lastPathComponent + " contains no desk records or private key.")
        } else {
          let picker = NSOpenPanel()
          picker.prompt = "Check public card"
          picker.message = "Choose the .pem card exported by the other Mac."
          guard picker.runModal() == .OK, let file = picker.url else { return }
          let remote = try recovery.fingerprint(role, file: file)
          let check = NSAlert()
          check.messageText = "Does every group match the other Mac?"
          check.informativeText =
            "Compare this fingerprint with the one shown on the \(role.other.lowercased()) screen. Cancel if any character differs or if you cannot check both screens."
          check.accessoryView = cardView(remote)
          check.addButton(withTitle: "Cancel")
          check.addButton(withTitle: "All groups match")
          guard check.runModal() == .alertSecondButtonReturn else { return }
          try recovery.link(role, "enroll", ["-public", file.path, "-fingerprint", remote])
        }
      }
      if role == .sender && hasSenderNetwork {
        changeSenderNetwork()
        return
      }
      guard let (name, sharing) = chooseNetwork(role) else { return }
      if role == .sender {
        try recovery.link(role, "discover", ["-bonjour", name])
        receiveStatus.menu?.items.first { $0.action == #selector(setupSender) }?.title =
          "Change Sender Network…"
        senderHelp()
      } else {
        try startReceiving(name, sharing)
      }
    } catch {
      transferNotice(
        "Setup could not finish",
        "Check that you selected the other Mac’s public card and a connected private network. Existing identities stay in place. Use Revoke a Connection to retire an old pairing. Your local desk still works."
      )
    }
  }

  private func senderHelp() {
    transferNotice(
      "Sending starts paused",
      "Start sharing on the other Mac. Reopen this app, choose Saved here → Manual → Sync now. Backups require separate approval on both Macs."
    )
  }

  private func changeSenderNetwork() {
    do {
      let current = try recovery.senderNetwork()
      if current == "!paused-required" {
        transferNotice("Pause sync first",
          "Choose Saved here → Paused on this desk, then return to Connections → Change Sender Network. Your current network is unchanged.")
        return
      }
      guard let (name, _) = chooseNetwork(.sender, current: current) else { return }
      guard try recovery.senderNetwork(from: current, to: name) == name else {
        throw TransferError.failed
      }
      let loaded = process.arguments?.contains("-peer-home") == true
      let restart = loaded ? "" : "Reopen the app first. "
      transferNotice("Sender network saved · Sync paused",
        restart + "Your pairing is unchanged. Choose Saved here → Manual → Sync now to check the connection, or choose Automatic.")
    } catch {
      transferNotice("Couldn’t verify the sender network",
        "Keep sync paused. Connect Wi-Fi or Ethernet to your trusted network, then reopen Change Sender Network to check the saved adapter. Your pairing and desk stay in place.")
    }
  }

  private func chooseNetwork(_ role: DeskRole, current: String? = nil) -> (String, Sharing)? {
    let picker = NSPopUpButton(frame: NSRect(x: 0, y: 0, width: 305, height: 30))
    let interfaces = SCNetworkInterfaceCopyAll() as? [SCNetworkInterface] ?? []
    for item in interfaces {
      guard let type = SCNetworkInterfaceGetInterfaceType(item) as String?,
        [kSCNetworkInterfaceTypeIEEE80211 as String, kSCNetworkInterfaceTypeEthernet as String]
          .contains(type),
        let name = SCNetworkInterfaceGetBSDName(item) as String?
      else { continue }
      let label = SCNetworkInterfaceGetLocalizedDisplayName(item) as String? ?? type
      picker.addItem(withTitle: "\(label) (\(name))")
      picker.lastItem?.representedObject = name
      if name == current { picker.select(picker.lastItem) }
    }
    guard picker.numberOfItems > 0 else {
      transferNotice("No local network found", "Connect Wi-Fi or Ethernet and try again.")
      return nil
    }
    let alert = NSAlert()
    alert.messageText =
      role == .sender ? "Choose a trusted connection" : "What can your paired desk access?"
    alert.informativeText =
      role == .sender
      ? "Bonjour will look for your paired Mac only when you sync."
      : "Bonjour advertises this Mac on the selected network. Backups include unencrypted notes and drafts. Calendar shares busy times only. The timer shares its type and time left. Stop before changing networks. Quitting stops sharing."
    if let current {
      alert.messageText = "Which connection should this desk use?"
      alert.informativeText =
        "Saved adapter: " + current + ". Choose a connected adapter on a trusted private network. Sync stays paused until you resume it."
    }
    let controls = SourceControls()
    alert.accessoryView = role == .sender ? picker : controls.view(picker)
    alert.addButton(withTitle: "Cancel")
    alert.addButton(withTitle: role == .sender ? "Save connection" : "Start sharing")
    while alert.runModal() == .alertSecondButtonReturn {
      guard let name = picker.selectedItem?.representedObject as? String else { return nil }
      let sharing = controls.selection
      if role == .receiver && !sharing.enabled {
        alert.messageText = "Choose at least one option"
        continue
      }
      if sharing.calendar && !calendarAllowed() { return nil }
      return (name, sharing)
    }
    return nil
  }

  private var received: URL { recovery.root.appendingPathComponent("Received Backups") }

  @objc func showReceived() {
    if manager.fileExists(atPath: received.path) {
      NSWorkspace.shared.open(received)
    } else {
      transferNotice("No received backups yet", "Start receiving on this Mac first.")
    }
  }

  private func startReceiving(_ name: String, _ sharing: Sharing) throws {
    guard sharing.enabled, receiving == nil else { throw TransferError.failed }
    if sharing.backups {
      try manager.createDirectory(
        at: received, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    }
    let task = Process()
    let input = Pipe()
    let output = Pipe()
    task.executableURL = recovery.helper
    task.arguments = [
      "-link", "receive", "-home", recovery.home(.receiver).path,
      "-bonjour", name,
    ] + sharing.arguments(received)
    guard fcntl(input.fileHandleForWriting.fileDescriptor, F_SETNOSIGPIPE, 1) == 0
    else { throw TransferError.failed }
    task.standardInput = input
    task.standardOutput = output
    task.standardError = FileHandle.nullDevice
    task.terminationHandler = { [weak self] child in
      DispatchQueue.main.async {
        guard let self = self, self.receiving === child else { return }
        let requested = self.receivePipe == nil
        self.receiving = nil
        self.receivePipe = nil
        self.receiveStatus.title = requested ? "Sharing off" : "Sharing interrupted"
        self.receiveStatus.menu?.title = "Connections"
        if !requested && !self.stopping {
          self.transferNotice(
            "Receiver stopped",
            "Check local network permission and folder access. Start sharing again on a trusted network."
          )
        }
      }
    }
    try task.run()
    receiving = task
    receivePipe = input
    receiveStatus.title = "Waiting for network · \(name)"
    receiveStatus.menu?.title = "Connections · Waiting"
    DispatchQueue.global().async { [weak self] in
      let handle = output.fileHandleForReading
      var line = Data()
      while let byte = handle.readData(ofLength: 1).first {
        if byte != 10 {
          guard line.count < 128 else { return }
          line.append(byte)
          continue
        }
        let message = String(decoding: line, as: UTF8.self)
        line.removeAll()
        if let request = sharing.query(message) {
          let expires = DispatchTime.now() + .milliseconds(3900)
          DispatchQueue.main.async { [weak self] in
            self?.answerSource(request, child: task, writer: input.fileHandleForWriting, expires: expires)
          }
          continue
        }
        guard message == "ready" || message == "waiting" else { continue }
        let ready = message == "ready"
        DispatchQueue.main.async {
          guard let self = self, self.receiving === task, self.receivePipe != nil else { return }
          self.receiveStatus.title =
            ready ? "Sharing · \(sharing.summary) · \(name)" : "Waiting for network · \(name)"
          self.receiveStatus.menu?.title =
            ready ? "Connections · Sharing" : "Connections · Waiting"
        }
      }
    }
  }

  @objc func stopReceiving() {
    guard let child = receiving, let pipe = receivePipe else { return }
    // Keep the process slot occupied until termination is confirmed.
    receivePipe = nil
    receiveStatus.title = "Stopping sharing…"
    receiveStatus.menu?.title = "Connections · Stopping"
    try? pipe.fileHandleForWriting.close()
    DispatchQueue.global().asyncAfter(deadline: .now() + 3) {
      if child.isRunning { child.terminate() }
    }
  }

  @objc func revokeConnection() {
    let roles = [DeskRole.sender, .receiver].filter {
      manager.fileExists(atPath: recovery.home($0).path)
    }
    guard !roles.isEmpty else {
      transferNotice("No connections set up", "Your local desk is available offline.")
      return
    }
    let picker = NSPopUpButton(frame: NSRect(x: 0, y: 0, width: 250, height: 30))
    picker.addItems(withTitles: roles.map { $0.label })
    let alert = NSAlert()
    alert.messageText = "Retire this connection?"
    alert.informativeText =
      "This identity will be disabled and archived locally. Prior backups stay in place. A transfer already received may finish. Pair again with new cards on both Macs to reconnect."
    alert.accessoryView = picker
    alert.addButton(withTitle: "Cancel")
    alert.addButton(withTitle: "Revoke")
    guard alert.runModal() == .alertSecondButtonReturn else { return }
    let role = roles[picker.indexOfSelectedItem]
    if role == .receiver { stopReceiving() }
    do {
      let dir = recovery.home(role)
      if !manager.fileExists(atPath: dir.appendingPathComponent("revoked").path) {
        try recovery.link(role, "revoke")
      }
      try manager.moveItem(
        at: dir, to: recovery.root.appendingPathComponent("Retired " + UUID().uuidString))
      if role == .sender {
        receiveStatus.menu?.items.first { $0.action == #selector(setupSender) }?.title =
          "Connect This Desk to a Mac…"
      }
      transferNotice(
        "Connection retired",
        "Reopen Quillperch before setting up another connection. Existing backups are unchanged."
      )
    } catch {
      transferNotice(
        "Revocation not confirmed",
        "Quit the app on both Macs to stop transfers. Preserve your connection folders and check their permissions."
      )
    }
  }
}
