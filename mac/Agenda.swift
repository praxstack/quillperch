import CryptoKit
import Foundation

// The calendar copy sent to the desk. No EventKit here, so tests can cover
// every rule with synthetic values and never ask for Calendar access.
struct AgendaCalendar: Equatable {
  let id: String
  let name: String
  let account: String
}

struct AgendaEvent {
  let id: String
  let calendar: String
  let title: String
  let start: Date
  let end: Date
  var occurrence: Date? = nil
  // One invitation has the same series in every account that received it.
  var series: String? = nil
  var allDay = false
  var cancelled = false
  var declined = false
}

enum Agenda {
  static let days = 14
  static let maxEvents = 300
  static let maxCalendars = 64

  // One visible line within the server's limit, counted as it counts.
  static func line(_ text: String?, max: Int, empty: String) -> String {
    let words = (text ?? "").unicodeScalars.split {
      $0.properties.generalCategory == .control || $0.properties.isWhitespace
    }.map(String.init).joined(separator: " ")
    guard !words.isEmpty else { return empty }
    var short = words
    if words.utf16.count > max {
      short = ""
      var used = 1
      for character in words {
        used += character.utf16.count
        if used > max { break }
        short.append(character)
      }
      short += "…"
    }
    return short
  }

  // EventKit identifiers can hold any text and repeat for every occurrence.
  static func key(_ parts: String...) -> String {
    SHA256.hash(data: Data(parts.joined(separator: "\u{0}").utf8)).prefix(16)
      .map { String(format: "%02x", $0) }.joined()
  }

  static func window(now: Date, zone: TimeZone) -> Date {
    var local = Calendar(identifier: .gregorian)
    local.timeZone = zone
    return local.date(byAdding: .day, value: days, to: local.startOfDay(for: now))
      ?? now.addingTimeInterval(Double(days) * 86400)
  }

  // Today's finished events stay, or a day of classes reads as empty by night.
  static func today(now: Date, zone: TimeZone) -> Date {
    var local = Calendar(identifier: .gregorian)
    local.timeZone = zone
    return local.startOfDay(for: now)
  }

  // Match acceptAgenda. At its five-minute ceiling an equal stamp is
  // accepted. Reset only when the desk also stops trusting the old stamp.
  static func stamp(now: Date, after last: Int) -> Int {
    let time = Int(now.timeIntervalSince1970)
    let limit = time + 300
    return last > limit ? time : min(limit, max(time, last + 1))
  }

  // Titles leave this Mac only for ticked calendars, so check again here.
  static func document(now: Date, zone: TimeZone, calendars: [AgendaCalendar], ticked: Set<String>,
                       events: [AgendaEvent], after last: Int = 0, off: Bool = false) -> Data? {
    var local = Calendar(identifier: .gregorian)
    local.timeZone = zone
    var utc = local
    utc.timeZone = TimeZone(secondsFromGMT: 0)!
    // A whole day is a date. Send it as UTC midnight so it stays that date.
    func date(_ moment: Date) -> Int {
      let day = local.dateComponents([.year, .month, .day], from: moment)
      return Int((utc.date(from: day) ?? moment).timeIntervalSince1970)
    }
    let from = today(now: now, zone: zone), until = window(now: now, zone: zone)
    let shown = Array(calendars.filter { ticked.contains($0.id) }.prefix(maxCalendars))
    let known = Set(shown.map(\.id))
    let asof = stamp(now: now, after: last)
    var seen = Set<String>(), invited: [String: (String, AgendaEvent, Int, Int)] = [:]
    var holders: [String: Set<String>] = [:]
    var found: [(String, AgendaEvent, Int, Int)] = []
    var rows: [(Int, String, [String: Any])] = [], finished = rows
    for event in events {
      guard known.contains(event.calendar), !event.cancelled, !event.declined,
            event.end >= event.start, event.start < until, event.end > from || event.start >= from,
            event.start.timeIntervalSince1970 >= 0, event.end.timeIntervalSince1970 < 253402214400
      else { continue }
      var start = Int(event.start.timeIntervalSince1970), end = Int(event.end.timeIntervalSince1970)
      if event.allDay {
        start = date(event.start)
        // The last moment is 23:59:59 or the next midnight, by source.
        end = date(event.end > event.start ? event.end.addingTimeInterval(-1) : event.start) + 86400
      }
      let id = key(event.calendar, event.id, String((event.occurrence ?? event.start).timeIntervalSince1970), String(start))
      // Readers refuse a whole copy with an event over a day old, which a 25
      // hour day would otherwise reach.
      guard end >= asof - 86400, seen.insert(id).inserted else { continue }
      // Keep one copy of an invitation. The lowest calendar key wins, so a whole
      // series stays in one calendar whatever order macOS answers in. A copy
      // renamed in one account or moved to another time is a different event.
      if let series = event.series, !series.isEmpty {
        let same = key(series, event.title, String(start), String(end), String(event.allDay))
        holders[same, default: []].insert(key(event.calendar))
        if let other = invited[same],
           (key(other.1.calendar), other.0) < (key(event.calendar), id) { continue }
        invited[same] = (id, event, start, end)
      } else {
        found.append((id, event, start, end))
      }
    }
    // The desk can hide a calendar. Name the others that hold the same event,
    // so it stays while one of them is shown.
    let shared = Dictionary(uniqueKeysWithValues: invited.map { ($1.0, holders[$0] ?? []) })
    for (id, event, start, end) in found + invited.values {
      var values: [String: Any] = ["id": id, "calendar": key(event.calendar), "title": line(event.title, max: 120, empty: "Untitled"),
                                   "start": start, "end": end, "allDay": event.allDay]
      if let also = shared[id]?.subtracting([key(event.calendar)]), !also.isEmpty { values["also"] = also.sorted() }
      let row: (Int, String, [String: Any]) = (start, id, values)
      if event.end < now || (event.end == now && event.start < now) { finished.append(row) } else { rows.append(row) }
    }
    // What is still to come has first call on the room. The latest finished
    // events fill what is left.
    func order(_ a: (Int, String, [String: Any]), _ b: (Int, String, [String: Any])) -> Bool { (a.0, a.1) < (b.0, b.1) }
    rows = Array(rows.sorted(by: order).prefix(maxEvents))
    rows = (finished.sorted(by: order).suffix(maxEvents - rows.count) + rows).sorted(by: order)
    var result: [String: Any] = [
      "asof": asof,
      "calendars": shown.map {
        ["id": key($0.id), "name": line($0.name, max: 60, empty: "Calendar"), "account": line($0.account, max: 60, empty: "Account")]
      },
      "events": rows.map(\.2),
    ]
    // Calendars are ticked and cannot be read. The desk says so.
    if off { result["off"] = true }
    guard let data = try? JSONSerialization.data(withJSONObject: result, options: [.sortedKeys, .withoutEscapingSlashes]),
          data.count <= 256 * 1024 else { return nil }
    return data
  }
}

// One request on the desk's private socket. Only this user's server may answer.
enum DeskSocket {
  static func put(_ path: String, _ body: Data, socket file: String) -> Bool {
    // "HTTP/1.1 2xx" is all this needs to know.
    exchange("PUT", path, body, socket: file, atMost: 12)?.starts(with: Data("HTTP/1.1 2".utf8)) == true
  }

  // The status and body of a short answer, or nil when none arrived.
  static func post(_ path: String, _ body: Data, socket file: String) -> (status: Int, body: Data)? {
    guard let reply = exchange("POST", path, body, socket: file, atMost: 1 << 16),
          reply.starts(with: Data("HTTP/1.1 ".utf8)), reply.count >= 12,
          let status = Int(String(decoding: reply[9..<12], as: UTF8.self)),
          let end = reply.range(of: Data("\r\n\r\n".utf8)) else { return nil }
    return (status, reply.subdata(in: end.upperBound..<reply.endIndex))
  }

  private static func exchange(_ method: String, _ path: String, _ body: Data, socket file: String, atMost most: Int) -> Data? {
    var address = sockaddr_un()
    let bytes = Array(file.utf8)
    guard bytes.count < MemoryLayout.size(ofValue: address.sun_path) else { return nil }
    address.sun_family = sa_family_t(AF_UNIX)
    withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: bytes) }
    let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else { return nil }
    defer { close(fd) }
    var on: Int32 = 1
    var limit = timeval(tv_sec: 5, tv_usec: 0)
    let size = socklen_t(MemoryLayout<timeval>.size)
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))
    setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &limit, size)
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &limit, size)
    let joined = withUnsafePointer(to: &address) {
      $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
        connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
      }
    }
    var user = uid_t(), group = gid_t()
    guard joined == 0, getpeereid(fd, &user, &group) == 0, user == getuid() else { return nil }
    var request = Data("\(method) \(path) HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: \(body.count)\r\nConnection: close\r\n\r\n".utf8)
    request.append(body)
    let sent = request.withUnsafeBytes { buffer -> Bool in
      var offset = 0
      while offset < buffer.count {
        let count = send(fd, buffer.baseAddress! + offset, buffer.count - offset, 0)
        if count < 0 && errno == EINTR { continue }
        guard count > 0 else { return false }
        offset += count
      }
      return true
    }
    guard sent else { return nil }
    var reply = Data()
    var chunk = [UInt8](repeating: 0, count: 1024)
    while reply.count < most {
      let count = recv(fd, &chunk, min(chunk.count, most - reply.count), 0)
      if count < 0 && errno == EINTR { continue }
      if count == 0 { break }
      guard count > 0 else { return nil }
      reply.append(contentsOf: chunk.prefix(count))
    }
    return reply
  }
}
