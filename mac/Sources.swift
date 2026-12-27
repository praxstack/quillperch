import AppKit
import EventKit

// Session-only permissions. Each capability is checked by the app and helper.
struct Sharing {
  var backups = false
  var calendar = false
  var timer = false
  var enabled: Bool { backups || calendar || timer }
  var summary: String {
    [backups ? "Backups" : nil, calendar ? "Busy times" : nil, timer ? "Timer" : nil]
      .compactMap { $0 }.joined(separator: " · ")
  }
  func arguments(_ folder: URL) -> [String] {
    var flags = backups ? ["-accept-backups", folder.path] : []
    if calendar { flags.append("-calendar") }
    if timer { flags.append("-timer") }
    return flags
  }

  // Only a fixed source label and a one-use correlation ID cross this pipe.
  func query(_ line: String) -> (String, String)? {
    let fields = line.split(separator: " ", omittingEmptySubsequences: false)
    guard fields.count == 2, fields[1].count == 48,
          fields[1].allSatisfy({ $0.isASCII && $0.isHexDigit }),
          (fields[0] == "busy" && calendar) || (fields[0] == "timer" && timer)
    else { return nil }
    return (String(fields[0]), String(fields[1]))
  }
}

struct SourceControls {
  let backups = NSButton(checkboxWithTitle: "Accept private desk backups", target: nil, action: nil)
  let calendar = NSButton(checkboxWithTitle: "Share Calendar busy times", target: nil, action: nil)
  let timer = NSButton(checkboxWithTitle: "Share desktop timer", target: nil, action: nil)
  var selection: Sharing {
    Sharing(backups: backups.state == .on, calendar: calendar.state == .on, timer: timer.state == .on)
  }
  func view(_ picker: NSPopUpButton) -> NSView {
    let panel = NSView(frame: NSRect(x: 0, y: 0, width: 310, height: 138))
    picker.setFrameOrigin(NSPoint(x: 0, y: 107))
    panel.addSubview(picker)
    for (index, button) in [backups, calendar, timer].enumerated() {
      button.frame = NSRect(x: 0, y: 70 - index * 34, width: 310, height: 30)
      panel.addSubview(button)
    }
    if #unavailable(macOS 14.0) {
      calendar.isEnabled = false
      calendar.title = "Calendar requires macOS 14"
    }
    return panel
  }
}

enum LocalSource {
  static func merge(_ slots: [[Int]], from: Int, until: Int) -> [[Int]] {
    var merged: [[Int]] = []
    for slot in slots.sorted(by: { $0[0] < $1[0] }) {
      let row = [max(slot[0], from), min(slot[1], until)]
      guard row[1] > row[0] else { continue }
      if let last = merged.last, row[0] <= last[1] {
        merged[merged.count - 1][1] = max(last[1], row[1])
      } else { merged.append(row) }
    }
    return merged
  }

  static func busy() -> [String: Any] {
    let now = Date()
    let stamp = Int(now.timeIntervalSince1970)
    let missing: [String: Any] = ["status": "unavailable", "checked": stamp, "intervals": []]
    guard #available(macOS 14.0, *),
          EKEventStore.authorizationStatus(for: .event) == .fullAccess,
          let until = Calendar.current.date(byAdding: .day, value: 2,
                                             to: Calendar.current.startOfDay(for: now)) else { return missing }
    let store = EKEventStore()
    let calendars = store.calendars(for: .event)
    guard !calendars.isEmpty else { return missing }
    let predicate = store.predicateForEvents(withStart: now, end: until, calendars: calendars)
    var slots: [[Int]] = []
    for event in store.events(matching: predicate) {
      guard !event.isAllDay, event.status != .canceled, event.availability != .free,
            event.attendees?.contains(where: { $0.isCurrentUser && $0.participantStatus == .declined }) != true
      else { continue }
      guard let start = event.startDate, let end = event.endDate else { return missing }
      if start < until && end > now {
        slots.append([Int(start.timeIntervalSince1970), Int(end.timeIntervalSince1970)])
      }
    }
    guard EKEventStore.authorizationStatus(for: .event) == .fullAccess else { return missing }
    return ["status": "ok", "checked": stamp, "asof": stamp, "source": "Mac Calendar", "until": Int(until.timeIntervalSince1970),
            "intervals": merge(slots, from: stamp, until: Int(until.timeIntervalSince1970))]
  }

  private struct Alarm: Decodable { let at: Double; let kind: String }
  static func timer(_ data: Data?, now: Double) -> [String: Any] {
    func sample(_ status: String, _ kind: String = "focus", _ seconds: Int = 0) -> [String: Any] {
      ["status": status, "kind": kind, "remaining": seconds, "asof": Int(now)]
    }
    guard let data, data.count <= 16384 else { return sample("unavailable") }
    do {
      guard let alarm = try JSONDecoder().decode(Alarm?.self, from: data) else { return sample("idle") }
      let left = alarm.at / 1000 - now
      guard left > 0, left <= 172800, ["focus-done", "break-over"].contains(alarm.kind)
      else { return sample("unavailable") }
      return sample("running", alarm.kind == "focus-done" ? "focus" : "break", Int(ceil(left)))
    } catch { return sample("unavailable") }
  }

  static func alarmFile(since launch: Date) -> Data? {
    let path = FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent("Library/Application Support/Kitestring/pending-alarm.json")
    let fd = open(path.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
    guard fd >= 0 else { return nil }
    let file = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
    defer { try? file.close() }
    var info = stat()
    guard fstat(fd, &info) == 0, info.st_mode & S_IFMT == S_IFREG, info.st_uid == getuid(),
          info.st_size <= 16384,
          Double(info.st_mtimespec.tv_sec) + Double(info.st_mtimespec.tv_nsec) / 1e9 >= launch.timeIntervalSince1970
    else { return nil }
    return try? file.read(upToCount: 16385)
  }
}

extension Pilot {
  // Requesting access never starts a listener. The user returns to Connections
  // to choose an interface and confirm this session after the system prompt.
  func calendarAllowed() -> Bool {
    guard #available(macOS 14.0, *) else { return false }
    switch EKEventStore.authorizationStatus(for: .event) {
    case .fullAccess: return true
    case .notDetermined:
      let store = EKEventStore()
      store.requestFullAccessToEvents { [weak self, store] granted, _ in
        _ = store
        DispatchQueue.main.async {
          guard let self, !self.stopping else { return }
          self.transferNotice(granted ? "Calendar access granted" : "Calendar access unavailable",
            "Sharing is still off. Return to Connections to choose what to share with the paired desk.")
        }
      }
    default:
      transferNotice("Calendar access unavailable",
        "Allow full access in System Settings → Privacy & Security → Calendars, or leave busy times unchecked.")
    }
    return false
  }

  func answerSource(_ query: (String, String), child: Process, writer: FileHandle, expires: DispatchTime) {
    guard !smoke, !stopping, receiving === child, receivePipe != nil, child.isRunning,
          DispatchTime.now() < expires, activeSources.insert(query.0).inserted else { return }
    let (name, id) = query
    let app = name == "timer" ? NSWorkspace.shared.runningApplications.first {
      $0.executableURL?.path.hasSuffix("/Kitestring.app/Contents/MacOS/Kitestring") == true
    } : nil
    let launched = app?.launchDate
    let queue = name == "timer" ? timerReads : calendarReads
    let replies = sourceReplies
    queue.async { [weak self] in
      defer {
        DispatchQueue.main.async { [weak self] in self?.activeSources.remove(name) }
      }
      guard child.isRunning, DispatchTime.now() < expires else { return }
      let result = name == "busy" ? LocalSource.busy() :
        LocalSource.timer(launched.flatMap(LocalSource.alarmFile), now: Date().timeIntervalSince1970)
      let json = try? JSONSerialization.data(withJSONObject: result)
      var response = Data((id + " ").utf8)
      if let json, json.count <= 256 * 1024 { response.append(json) }
      else { response.append(Data("{}".utf8)) }
      response.append(10)
      let line = response
      DispatchQueue.main.async {
        guard let self, !self.stopping, self.receiving === child, self.receivePipe != nil, app?.isTerminated != true else { return }
        replies.async { if child.isRunning && DispatchTime.now() < expires { try? writer.write(contentsOf: line) } }
      }
    }
  }
}
