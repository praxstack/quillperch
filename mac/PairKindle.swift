import AppKit

// Shows a short code to type on the Kindle. The bundled helper makes the code
// and listens for the Kindle only while this window is open.
final class PairKindle: NSObject, NSWindowDelegate {
  struct Code: Decodable, Equatable { let digits: String, network: String }
  struct Reply: Decodable, Equatable {
    var id: String?
    var state: String?
    var reason: String?
    var message: String?
    var error: String?
    var seconds: Int?
    var codes: [Code]?
  }
  typealias Transport = ([String: String], @escaping (Reply?) -> Void) -> Void

  private let ask: Transport
  private let confirm: (NSWindow, @escaping (Bool) -> Void) -> Void
  private(set) var window: NSWindow?
  private(set) var shown = Reply()
  private var id: String?
  private var timer: Timer?
  private var asking = false
  private var visit = 0 // answers to an earlier visit are dropped
  private var missed = 0
  // A start without an answer may still have left a code in the helper, which
  // ends it after 15 seconds. Until then a new start is refused as busy.
  private var tries = 0
  private var again = false
  static let maxTries = 20
  static let mayMiss = 2 // each takes up to 5 seconds, and the code lives for 15
  // Without this the system may slow the timer of a covered window so far that
  // the helper takes the window for closed.
  private(set) var awake: NSObjectProtocol?

  convenience init(socket: @escaping () -> String?) {
    self.init(ask: { request, done in
      let file = socket()
      DispatchQueue.global().async {
        var reply: Reply?
        if let file, let body = try? JSONEncoder().encode(request), let got = DeskSocket.post("/pair", body, socket: file) {
          reply = try? JSONDecoder().decode(Reply.self, from: got.body)
        }
        DispatchQueue.main.async { done(reply) }
      }
    }, confirm: PairKindle.question)
  }

  init(ask: @escaping Transport, confirm: @escaping (NSWindow, @escaping (Bool) -> Void) -> Void) {
    self.ask = ask
    self.confirm = confirm
  }

  // 123456789 is easier to read as 123 456 789.
  static func grouped(_ digits: String) -> String {
    let all = Array(digits)
    return stride(from: 0, to: all.count, by: 3).map { String(all[$0..<min($0 + 3, all.count)]) }.joined(separator: " ")
  }

  @objc func show() {
    prepare()
    window?.makeKeyAndOrderFront(nil)
  }

  func prepare() {
    if window == nil {
      let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 420, height: 270),
                            styleMask: [.titled, .closable], backing: .buffered, defer: false)
      window.title = "Pair a Kindle"
      window.isReleasedWhenClosed = false
      window.delegate = self
      window.center()
      self.window = window
    }
    if timer == nil { start() }
  }

  @objc func start() {
    visit += 1
    let mine = visit
    asking = false
    again = false
    missed = 0
    timer?.invalidate()
    // Keep asking while a menu is open too, or the helper ends the code.
    let timer = Timer(timeInterval: 1, repeats: true) { [weak self] _ in self?.poll() }
    RunLoop.main.add(timer, forMode: .common)
    self.timer = timer
    draw(Reply(state: "starting", message: "Getting a code."))
    guard let old = id else { return begin(mine) }
    // The helper may still show the last code. It gives out one at a time.
    id = nil
    ask(["action": "stop", "id": old]) { [weak self] _ in
      guard let self, mine == self.visit else { return }
      self.begin(mine)
    }
  }

  private func begin(_ mine: Int) {
    ask(["action": "start"]) { [weak self] reply in
      guard let self else { return }
      if reply == nil {
        self.tries = Self.maxTries
      } else if reply?.reason != "busy" {
        self.tries = 0
      }
      guard mine == self.visit else {
        // The window closed before the code arrived.
        if let id = reply?.id { self.ask(["action": "stop", "id": id]) { _ in } }
        return
      }
      if self.tries > 0, reply?.reason == "busy" {
        self.tries -= 1
        self.again = true // at the next second
        return
      }
      self.id = reply?.id
      self.take(reply)
    }
  }

  func poll() {
    if again {
      again = false
      begin(visit)
      return
    }
    guard let id, !asking, shown.state == "waiting" || shown.state == "finishing" else { return }
    asking = true
    let mine = visit
    ask(["action": "status", "id": id]) { [weak self] reply in
      guard let self, mine == self.visit else { return }
      self.asking = false
      self.missed = reply == nil ? self.missed + 1 : 0
      // One lost answer says nothing about the code.
      if reply == nil && self.missed <= Self.mayMiss { return }
      self.take(reply)
    }
  }

  private func take(_ reply: Reply?) {
    var next = reply ?? Reply(message: "Quillperch did not answer. Close this window and try again.")
    if let error = next.error {
      next.message = error == "recovery" ? "Open your desk first. Pairing starts when the desk can be read." : error
    }
    if next.state == nil { next.state = "ended" }
    draw(next)
  }

  @objc func finish() { window?.close() }

  // The code was right and the Kindle may already have its half. This takes a
  // second or two, and the helper ends it by itself after a minute.
  func windowShouldClose(_ sender: NSWindow) -> Bool { shown.state != "finishing" }

  func windowWillClose(_ notification: Notification) {
    visit += 1
    timer?.invalidate()
    timer = nil
    again = false
    if let id { ask(["action": "stop", "id": id]) { _ in } }
    id = nil
    draw(Reply()) // a closed window keeps no code
  }

  @objc func unpair() {
    guard let window else { return }
    confirm(window) { [weak self] yes in
      guard let self, yes, self.timer != nil else { return }
      let mine = self.visit
      self.ask(["action": "unpair"]) { [weak self] reply in
        guard let self, mine == self.visit else { return }
        if reply?.state == "unpaired" { self.start() } else { self.take(reply) }
      }
    }
  }

  private static func question(_ window: NSWindow, _ answer: @escaping (Bool) -> Void) {
    let alert = NSAlert()
    alert.messageText = "Unpair this Mac from its Kindle?"
    alert.informativeText = "Both desks keep their contents and stop sharing. Unpair the Kindle too: tap its sync button, then Unpair this Kindle."
    alert.addButton(withTitle: "Unpair")
    alert.addButton(withTitle: "Cancel")
    alert.beginSheetModal(for: window) { answer($0 == .alertFirstButtonReturn) }
  }

  // MARK: Drawing

  private static func text(_ value: String, _ font: NSFont, quiet: Bool = false) -> NSTextField {
    let label = NSTextField(wrappingLabelWithString: value)
    label.font = font
    label.alignment = .center
    label.isSelectable = false
    if quiet { label.textColor = .secondaryLabelColor }
    return label
  }

  static func left(_ seconds: Int) -> String {
    seconds >= 60 ? "Works once. About \((seconds + 30) / 60) min left." : "Works once. Less than a minute left."
  }

  private func draw(_ next: Reply) {
    let old = shown
    shown = next
    let live = next.state == "starting" || next.state == "waiting" || next.state == "finishing"
    if live, awake == nil {
      awake = ProcessInfo.processInfo.beginActivity(options: .userInitiatedAllowingIdleSystemSleep, reason: "Showing a pairing code")
    } else if !live, let held = awake {
      ProcessInfo.processInfo.endActivity(held)
      awake = nil
    }
    guard let window else { return }
    let time = next.seconds.map(Self.left)
    // Only the time changes most seconds. Leave the rest, and the focus, alone.
    var same = next
    same.seconds = old.seconds
    if same == old, old.state != nil, let content = window.contentView {
      if let time { (content.viewWithTag(Self.timeTag) as? NSTextField)?.stringValue = time }
      return
    }
    let stack = NSStackView()
    stack.orientation = .vertical
    stack.spacing = 12
    stack.edgeInsets = NSEdgeInsets(top: 22, left: 24, bottom: 20, right: 24)
    let codes = next.codes ?? []
    for code in codes {
      if codes.count > 1 {
        stack.addArrangedSubview(Self.text("If the Kindle is on \(code.network)", .systemFont(ofSize: 12), quiet: true))
      }
      let label = Self.text(Self.grouped(code.digits), .monospacedDigitSystemFont(ofSize: codes.count > 1 ? 30 : 44, weight: .semibold))
      label.setAccessibilityLabel("Code " + code.digits.map(String.init).joined(separator: " "))
      stack.addArrangedSubview(label)
    }
    if let message = next.message { stack.addArrangedSubview(Self.text(message, .systemFont(ofSize: 14))) }
    if codes.count == 1 {
      stack.addArrangedSubview(Self.text("Your Kindle must be on the same Wi-Fi as this Mac, \(codes[0].network).", .systemFont(ofSize: 12), quiet: true))
    }
    if let time {
      let label = Label(wrappingLabelWithString: time)
      label.font = .systemFont(ofSize: 12)
      label.textColor = .secondaryLabelColor
      label.alignment = .center
      label.isSelectable = false
      stack.addArrangedSubview(label)
    }
    var buttons = [NSButton(title: next.state == "paired" ? "Done" : next.state == "ended" ? "Close" : "Cancel",
                            target: self, action: #selector(finish))]
    if next.state == "ended" {
      buttons.append(next.reason == "paired" ? NSButton(title: "Unpair…", target: self, action: #selector(unpair))
        : NSButton(title: "Get a New Code", target: self, action: #selector(start)))
    }
    buttons.last?.keyEquivalent = next.reason == "paired" || next.state == "waiting" || next.state == "finishing" ? "" : "\r"
    if next.state == "waiting" { buttons[0].keyEquivalent = "\u{1b}" }
    buttons[0].isEnabled = next.state != "finishing"
    stack.addArrangedSubview(NSStackView(views: buttons))
    for item in stack.arrangedSubviews where item is NSTextField {
      item.widthAnchor.constraint(equalToConstant: 372).isActive = true
    }
    window.contentView = stack
    window.setContentSize(NSSize(width: 420, height: max(170, stack.fittingSize.height)))
    if old.state != nil, old.message != next.message, let message = next.message {
      NSAccessibility.post(element: window, notification: .announcementRequested,
                           userInfo: [.announcement: message, .priority: NSAccessibilityPriorityLevel.high.rawValue])
    }
  }

  static let timeTag = 81
  private final class Label: NSTextField {
    override var tag: Int { get { PairKindle.timeTag } set {} }
  }
}
