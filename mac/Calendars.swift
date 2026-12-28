import AppKit
import EventKit

// macOS already syncs iCloud, Google, Exchange and CalDAV. This window picks
// which of those calendars the desk shows. The app holds no account passwords.
final class Calendars: NSObject, NSWindowDelegate {
  enum Access: String { case allowed, ask, refused }
  struct Row: Equatable {
    let id: String
    let name: String
    let source: String
    let account: String
    let color: NSColor
  }

  static let choice = "agendaCalendars"
  typealias Reading = (rows: [Row], events: [AgendaEvent])
  private let socket: () -> String?
  // Tests replace these, so they never meet a real calendar, choice or desk.
  private let access: () -> Access
  private let choices: UserDefaults
  private let reader: ((Set<String>, Date) -> Reading)?
  private let mayRead: (String) -> Bool
  private let put: (String, Data, String) -> Bool
  private let queue = DispatchQueue(label: "desk.agenda")
  private var readingChoices = false
  private var store: EKEventStore?
  private var observers: [(NotificationCenter, NSObjectProtocol)] = []
  private var timer: Timer?
  private var pending: DispatchWorkItem?
  private(set) var window: NSWindow?
  private var drawn: (rows: [Row], access: Access, ticked: Set<String>)?
  private var rows: [Row] = []
  private var status = ""
  private var lastSuccess = 0
  // Used on the queue only.
  private var lastStamp = 0
  private var fetched = -Double.infinity
  private var cleared: Bool? // the last copy was empty, and whether it said access is off
  private var loaded = false
  private let opened = ProcessInfo.processInfo.systemUptime
  var grace = 120.0 // seconds macOS gets to load its calendars

  init(socket: @escaping () -> String?, access: @escaping () -> Access = { Calendars.access() },
       choices: UserDefaults = .standard, reader: ((Set<String>, Date) -> Reading)? = nil,
       mayRead: @escaping (String) -> Bool = { DeskSocket.post("/calendar-access", Data(), socket: $0)?.status == 204 },
       put: @escaping (String, Data, String) -> Bool = { DeskSocket.put($0, $1, socket: $2) }) {
    self.socket = socket
    self.access = access
    self.choices = choices
    self.reader = reader
    self.mayRead = mayRead
    self.put = put
  }

  // Reading the status never shows a prompt.
  // Access that only adds events cannot read them, so it counts as refused.
  static func access(_ status: EKAuthorizationStatus = EKEventStore.authorizationStatus(for: .event)) -> Access {
    if #available(macOS 14.0, *) {
      switch status {
      case .fullAccess: return .allowed
      case .notDetermined: return .ask
      default: return .refused
      }
    }
    return status == .authorized ? .allowed : status == .notDetermined ? .ask : .refused
  }

  // nil means the person has never chosen, so there is nothing to send.
  private var ticked: Set<String>? {
    get { choices.stringArray(forKey: Self.choice).map(Set.init) }
    set { choices.set(newValue.map { $0.sorted() }, forKey: Self.choice) }
  }

  // MARK: Refresh

  func start() {
    guard timer == nil else { return }
    let center = NotificationCenter.default, work = NSWorkspace.shared.notificationCenter
    for (from, name) in [(center, Notification.Name.EKEventStoreChanged), (center, .NSCalendarDayChanged),
                         (center, .NSSystemTimeZoneDidChange), (center, .NSSystemClockDidChange),
                         (work, NSWorkspace.didWakeNotification)] {
      observers.append((from, from.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
        self?.refresh()
      }))
    }
    let timer = Timer(timeInterval: 300, repeats: true) { [weak self] _ in self?.refresh() }
    timer.tolerance = 30
    RunLoop.main.add(timer, forMode: .common)
    self.timer = timer
    refresh()
  }

  func stop() {
    timer?.invalidate()
    timer = nil
    pending?.cancel()
    observers.forEach { $0.0.removeObserver($0.1) }
    observers = []
  }

  // Changes arrive in bursts. Read once after they settle.
  func refresh(after delay: Double = 0.7) {
    pending?.cancel()
    let work = DispatchWorkItem { [weak self] in self?.send() }
    pending = work
    DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: work)
  }

  // The calendars and events this Mac may read now, or nil without access.
  private func source(_ access: Access) -> ((Set<String>, Date) -> Reading)? {
    guard access == .allowed else { store = nil; return nil }
    if let reader { return reader }
    let store = self.store ?? EKEventStore()
    self.store = store
    return { [weak self] ticked, now in
      // On the queue, so it never overlaps a read of the same store.
      if self?.due(ProcessInfo.processInfo.systemUptime) == true { store.refreshSourcesIfNecessary() }
      let calendars = store.calendars(for: .event)
      let chosen = calendars.filter { ticked.contains($0.calendarIdentifier) }
      // An empty list would search every calendar.
      guard !chosen.isEmpty else { return (Self.rows(calendars), []) }
      let range = store.predicateForEvents(withStart: Agenda.today(now: now, zone: .current),
                                            end: Agenda.window(now: now, zone: .current), calendars: chosen)
      return (Self.rows(calendars), store.events(matching: range).compactMap(Self.event))
    }
  }

  // Ask the accounts for news at most every four minutes. The answer arrives
  // as EKEventStoreChanged, which reads again and must not ask again.
  func due(_ up: Double) -> Bool {
    guard up - fetched >= 240 else { return false }
    fetched = up
    return true
  }

  // Ask before reading EventKit, even when the window is closed.
  func send() {
    guard let file = socket() else { return }
    queue.async { [weak self] in
      guard let self else { return }
      let allowed = self.mayRead(file)
      DispatchQueue.main.async {
        if allowed { self.sendAllowed(file) }
        else {
          self.rows = []
          self.status = "Calendar sharing is off. Check Connectors."
          self.draw()
        }
      }
    }
  }

  private func sendAllowed(_ file: String) {
    if self.ticked == nil { status = "" }
    let access = self.access()
    let ticked = self.ticked
    let paused = choices.bool(forKey: "agendaDisconnected") && window?.isVisible != true
    let read = paused ? nil : source(access)
    queue.async { [weak self] in
      guard let self else { return }
      let now = Date()
      let (rows, events) = read?(ticked ?? [], now) ?? ([], [])
      var sent: Bool?
      // A tick means the calendars were readable once. Without access now, for
      // any reason, the copy is withdrawn. This also runs when the app opens.
      // Right after opening, no calendars at all can mean macOS has not loaded
      // them yet. Later it means the last one was deleted.
      if !rows.isEmpty { self.loaded = true }
      let waiting = access == .allowed && rows.isEmpty && ticked?.isEmpty == false && !self.loaded
        && ProcessInfo.processInfo.systemUptime - self.opened < self.grace
      if waiting {
        DispatchQueue.main.async { if self.timer != nil { self.refresh(after: 30) } }
      }
      if let ticked, !waiting {
        let empty = !rows.contains { ticked.contains($0.id) }
        let off = empty && access != .allowed && !ticked.isEmpty && !paused
        if !empty || self.cleared != off {
          let data = Agenda.document(now: now, zone: .current,
                                     calendars: rows.map { AgendaCalendar(id: $0.id, name: $0.name, account: $0.account) },
                                     ticked: ticked, events: events, after: self.lastStamp, off: off)
          let done = data.map { self.put("/agenda", $0, file) } ?? false
          if done { self.lastStamp = Agenda.stamp(now: now, after: self.lastStamp) }
          self.cleared = done && empty ? off : nil
          sent = done
        }
      }
      DispatchQueue.main.async {
        if let sent {
          if sent { self.lastSuccess = Int(Date().timeIntervalSince1970) }
          self.status = sent ? "Desk updated \(DateFormatter.localizedString(from: Date(), dateStyle: .none, timeStyle: .short))."
            : "The desk could not be updated. Trying again shortly."
          if !sent && self.timer != nil { self.refresh(after: 30) }
        }
        self.rows = rows
        self.draw()
      }
    }
  }

  private static func event(_ event: EKEvent) -> AgendaEvent? {
    guard let start = event.startDate, let end = event.endDate, let calendar = event.calendar else { return nil }
    return AgendaEvent(id: event.eventIdentifier ?? event.calendarItemIdentifier, calendar: calendar.calendarIdentifier,
                       title: event.title ?? "", start: start, end: end, occurrence: event.occurrenceDate,
                       series: event.calendarItemExternalIdentifier,
                       allDay: event.isAllDay, cancelled: event.status == .canceled,
                       declined: event.attendees?.contains { $0.isCurrentUser && $0.participantStatus == .declined } == true)
  }

  private static func rows(_ calendars: [EKCalendar]) -> [Row] {
    label(calendars.map {
      Row(id: $0.calendarIdentifier, name: $0.title, source: $0.source?.sourceIdentifier ?? "",
          account: $0.source?.title ?? "Other", color: $0.color ?? .gray)
    })
  }

  // Two accounts can share a name, such as "Google". Number them apart.
  static func label(_ rows: [Row]) -> [Row] {
    var accounts: [String: [String]] = [:]
    for row in rows where accounts[row.account]?.contains(row.source) != true {
      accounts[row.account, default: []].append(row.source)
    }
    return rows.map { row in
      let same = accounts[row.account]!.sorted()
      let name = same.count > 1 ? "\(row.account) (\(same.firstIndex(of: row.source)! + 1))" : row.account
      return Row(id: row.id, name: row.name, source: row.source, account: name, color: row.color)
    }.sorted {
      let account = $0.account.localizedStandardCompare($1.account)
      return account == .orderedSame ? $0.name.localizedStandardCompare($1.name) == .orderedAscending : account == .orderedAscending
    }
  }

  // MARK: Window

  @objc func show() {
    prepare()
    window?.makeKeyAndOrderFront(nil)
    refresh(after: 0)
  }

  func prepare() {
    if window == nil {
      let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 440, height: 520),
                            styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
      window.title = "Calendars"
      window.isReleasedWhenClosed = false
      window.contentMinSize = NSSize(width: 380, height: 320)
      window.center()
      self.window = window
    }
    draw()
  }

  // A rebuild drops keyboard and VoiceOver focus. Most refreshes change only
  // the note, so rebuild when the choices changed and put the focus back.
  private func draw() {
    guard let window else { return }
    let next = (rows: rows, access: access(), ticked: ticked ?? [])
    if let drawn, drawn == next {
      (window.contentView?.viewWithTag(Self.noteTag) as? NSTextField)?.stringValue = note(next.ticked)
      return
    }
    drawn = next
    let old = (window.contentView?.viewWithTag(Self.listTag) as? List)?.enclosingScrollView?.contentView.bounds.origin
    let focus = (window.firstResponder as? NSButton).map(Self.name)
    window.contentView = view(next.rows, access: next.access, ticked: next.ticked)
    window.contentView?.layoutSubtreeIfNeeded()
    if let focus, let content = window.contentView {
      let buttons = Self.buttons(content)
      window.makeFirstResponder(buttons.first { Self.name($0) == focus } ?? buttons.first)
    }
    if let old, let list = window.contentView?.viewWithTag(Self.listTag) { list.scroll(old) }
  }

  // A tick box is known by its calendar, any other button by what it does.
  private static func name(_ button: NSButton) -> String {
    button.identifier?.rawValue ?? button.action.map(NSStringFromSelector) ?? ""
  }

  static func buttons(_ view: NSView) -> [NSButton] {
    ((view as? NSButton).map { [$0] } ?? []) + view.subviews.flatMap(buttons)
  }

  private func note(_ ticked: Set<String>) -> String {
    ticked.isEmpty && status.isEmpty ? "Nothing is ticked." : status
  }

  static let listTag = 71
  static let noteTag = 72
  final class List: NSStackView {
    override var isFlipped: Bool { true }
    override var tag: Int { Calendars.listTag }
  }

  private static func text(_ value: String, bold: Bool = false, small: Bool = false) -> NSTextField {
    let label = NSTextField(wrappingLabelWithString: value)
    label.font = bold ? .boldSystemFont(ofSize: 13) : .systemFont(ofSize: small ? 11 : 13)
    if small { label.textColor = .secondaryLabelColor }
    label.isSelectable = false
    return label
  }

  func view(_ rows: [Row], access: Access, ticked: Set<String>) -> NSView {
    let list = List()
    list.orientation = .vertical
    list.alignment = .leading
    list.spacing = 7
    list.edgeInsets = NSEdgeInsets(top: 10, left: 12, bottom: 10, right: 12)
    var account: String?
    for row in access == .allowed ? rows : [] {
      if row.account != account {
        account = row.account
        if let last = list.arrangedSubviews.last { list.setCustomSpacing(16, after: last) }
        list.addArrangedSubview(Self.text(row.account, bold: true))
      }
      let box = NSButton(checkboxWithTitle: row.name, target: self, action: #selector(toggle))
      box.identifier = NSUserInterfaceItemIdentifier(row.id)
      box.state = ticked.contains(row.id) ? .on : .off
      box.lineBreakMode = .byTruncatingTail
      box.toolTip = row.name
      box.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
      box.setAccessibilityLabel("\(row.name), \(row.account)")
      let swatch = NSBox()
      swatch.boxType = .custom
      swatch.borderWidth = 0
      swatch.cornerRadius = 5
      swatch.fillColor = row.color
      swatch.widthAnchor.constraint(equalToConstant: 10).isActive = true
      swatch.heightAnchor.constraint(equalToConstant: 10).isActive = true
      let line = NSStackView(views: [swatch, box])
      line.spacing = 8
      list.addArrangedSubview(line)
    }
    if access == .allowed && rows.isEmpty { list.addArrangedSubview(Self.text("No calendars found on this Mac yet.")) }
    if access != .allowed {
      list.addArrangedSubview(Self.text(access == .ask
        ? "Quillperch needs to read your calendars before you can choose any. macOS will ask you next. Nothing is shown until you tick it."
        : "Calendar access is off. Turn on full access for Quillperch in System Settings → Privacy & Security → Calendars."))
      list.addArrangedSubview(NSButton(title: access == .ask ? "Allow calendar access…" : "Open Calendar privacy settings",
                                       target: self, action: access == .ask ? #selector(allow) : #selector(privacy)))
    }

    for item in list.arrangedSubviews {
      item.widthAnchor.constraint(lessThanOrEqualTo: list.widthAnchor, constant: -24).isActive = true
    }

    let scroll = NSScrollView()
    scroll.hasVerticalScroller = true
    scroll.borderType = .lineBorder
    scroll.documentView = list
    list.translatesAutoresizingMaskIntoConstraints = false
    let intro = Self.text("Tick the calendars to show on this desk. Their event titles and times are also copied to your paired Kindle.")
    let add = NSButton(title: "Add account…", target: self, action: #selector(addAccount))
    let note = Self.text(note(ticked), small: true)
    note.tag = Self.noteTag
    let page = NSStackView(views: [intro, scroll, add, note])
    page.orientation = .vertical
    page.alignment = .leading
    page.spacing = 12
    page.edgeInsets = NSEdgeInsets(top: 18, left: 18, bottom: 16, right: 18)
    scroll.setContentHuggingPriority(.defaultLow, for: .vertical)
    NSLayoutConstraint.activate([
      scroll.widthAnchor.constraint(equalTo: page.widthAnchor, constant: -36),
      intro.widthAnchor.constraint(equalTo: scroll.widthAnchor),
      note.widthAnchor.constraint(equalTo: scroll.widthAnchor),
      list.topAnchor.constraint(equalTo: scroll.contentView.topAnchor),
      list.leadingAnchor.constraint(equalTo: scroll.contentView.leadingAnchor),
      list.widthAnchor.constraint(equalTo: scroll.contentView.widthAnchor),
    ])
    return page
  }

  // Calendars that are missing for now keep their tick.
  static func change(_ ticked: Set<String>, _ id: String, _ on: Bool) -> Set<String> {
    on ? ticked.union([id]) : ticked.subtracting([id])
  }

  @objc private func toggle(_ box: NSButton) {
    guard let id = box.identifier?.rawValue else { return }
    guard socket().map(mayRead) == true, access() == .allowed else { drawn = nil; draw(); return }
    choose(id, box.state == .on, fromBox: true)
  }

  private func choose(_ id: String, _ on: Bool, fromBox: Bool = false) {
    if on { choices.removeObject(forKey: "agendaDisconnected") }
    ticked = Self.change(ticked ?? [], id, on)
    if fromBox { drawn?.ticked = ticked ?? [] }
    status = "Updating the desk…"
    draw()
    refresh()
  }

  // Only allow may show a permission prompt. List and changes read fresh
  // calendar names on the same queue as the feed, without asking for events.
  func command(_ action: String, target: String = "", until: Date = Date().addingTimeInterval(9),
               request: ((Access) -> Void)? = nil, reply: @escaping ([String: Any]) -> Void) {
    guard Date() < until else { reply(["error": "busy"]); return }
    if action == "account" {
      open("com.apple.Internet-Accounts-Settings.extension")
      reply([:])
      return
    }
    if action == "allow" { choices.set(false, forKey: "agendaDisconnected") }
    if action == "disconnect" {
      choices.set(true, forKey: "agendaDisconnected")
      ticked = []
      draw()
      refresh(after: 0)
      reply([:])
      return
    }
    let permission = access()
    if action == "status" {
      let paused = choices.object(forKey: "agendaDisconnected") as? Bool
      reply(["access": permission.rawValue, "enabled": paused.map { !$0 } ?? (ticked?.isEmpty == false)])
      return
    }
    if permission != .allowed {
      if action == "allow" {
        if let request { request(permission) }
        else if permission == .ask { allow() }
        else { privacy() }
      }
      reply(["access": permission.rawValue])
      return
    }
    if action == "allow" {
      reply(["access": permission.rawValue])
      return
    }
    guard !readingChoices, let read = source(permission) else { reply(["error": "busy"]); return }
    readingChoices = true
    queue.async {
      let rows = read([], Date()).rows
      DispatchQueue.main.async {
        self.readingChoices = false
        guard Date() < until else { reply(["error": "busy"]); return }
        let current = self.access()
        guard current == .allowed else { reply(["access": current.rawValue]); return }
        var result: [String: Any] = ["access": current.rawValue]
        let ticked = self.ticked ?? []
        func item(_ row: Row, _ on: Bool) -> [String: Any] {
          ["id": row.id, "name": row.name, "account": row.account, "shared": on]
        }
        if action == "list" {
          result["last"] = self.lastSuccess
          result["calendars"] = rows.map { item($0, ticked.contains($0.id)) }
        } else if action == "share" || action == "unshare" {
          let ids = rows.filter { $0.id == target }
          let matches = ids.isEmpty ? rows.filter { $0.name == target || $0.account + "/" + $0.name == target } : ids
          guard matches.count == 1, let row = matches.first else {
            reply(["error": matches.isEmpty ? "missing" : "ambiguous"])
            return
          }
          let on = action == "share"
          self.rows = rows
          self.choose(row.id, on)
          result["calendar"] = item(row, on)
        } else { reply(["error": "invalid"]); return }
        reply(result)
      }
    }
  }

  @objc private func allow() {
    guard socket().map(mayRead) == true, access() == .ask else { draw(); return }
    let asking = EKEventStore()
    let done: (Bool, Error?) -> Void = { [weak self] _, _ in
      _ = asking
      DispatchQueue.main.async {
        // A store opened before the answer keeps seeing nothing.
        self?.store = nil
        self?.draw()
        self?.refresh(after: 0)
      }
    }
    if #available(macOS 14.0, *) { asking.requestFullAccessToEvents(completion: done) }
    else { asking.requestAccess(to: .event, completion: done) }
  }

  private func open(_ pane: String) {
    if let url = URL(string: "x-apple.systempreferences:" + pane) { NSWorkspace.shared.open(url) }
  }

  @objc private func privacy() { open("com.apple.preference.security?Privacy_Calendars") }

  @objc private func addAccount() {
    guard let window else { return }
    let alert = NSAlert()
    alert.messageText = "Add a calendar account to this Mac"
    alert.informativeText = """
      Accounts are added in System Settings, and Quillperch never sees your password.

      iCloud: sign in, open iCloud → See All and turn on Calendars.

      Gmail: choose Add Account → Google, sign in and turn on Calendars. Repeat for each Gmail address. They can all stay on.

      New calendars appear here after macOS syncs them. Then tick the ones you want.
      """
    alert.addButton(withTitle: "Open Internet Accounts")
    alert.addButton(withTitle: "Cancel")
    alert.beginSheetModal(for: window) { [weak self] answer in
      if answer == .alertFirstButtonReturn { self?.open("com.apple.Internet-Accounts-Settings.extension") }
    }
  }

  // MARK: Smoke test. Synthetic rows, no window on screen and no EventKit store.

  static func check() -> Bool {
    let rows = label([
      Row(id: "b", name: "Study", source: "2", account: "Google", color: .systemBlue),
      Row(id: "a", name: "Study", source: "1", account: "Google", color: .systemRed),
      Row(id: "c", name: "Home", source: "3", account: "iCloud", color: .systemGreen),
    ])
    let calendars = Calendars { nil }
    func boxes(_ view: NSView) -> [NSButton] {
      ((view as? NSButton).map { $0.identifier == nil ? [] : [$0] } ?? []) + view.subviews.flatMap(boxes)
    }
    let fresh = calendars.view(rows, access: .allowed, ticked: [])
    fresh.frame = NSRect(x: 0, y: 0, width: 440, height: 520)
    fresh.layoutSubtreeIfNeeded()
    let found = boxes(fresh)
    guard rows.map(\.account) == ["Google (1)", "Google (2)", "iCloud"], rows.map(\.id) == ["a", "b", "c"],
          found.count == 3, found.allSatisfy({ $0.state == .off && $0.frame.width > 20 }),
          boxes(calendars.view(rows, access: .allowed, ticked: ["b"])).filter({ $0.state == .on }).map({ $0.identifier?.rawValue }) == ["b"],
          boxes(calendars.view(rows, access: .refused, ticked: ["b"])).isEmpty,
          change(["gone"], "a", true) == ["gone", "a"], change(["gone", "a"], "a", false) == ["gone"]
    else { return false }
    print("Calendar choices start empty and accounts stay apart")
    return true
  }
}
