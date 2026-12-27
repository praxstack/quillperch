import Foundation

// Synthetic values only. This never touches EventKit or a real calendar.
@main
struct TestAgenda {
  static func moment(_ text: String) -> Date { ISO8601DateFormatter().date(from: text)! }
  static func read(_ data: Data?) -> [String: Any] {
    try! JSONSerialization.jsonObject(with: data!) as! [String: Any]
  }
  static func events(_ data: Data?) -> [[String: Any]] { read(data)["events"] as! [[String: Any]] }

  static func main() throws {
    let berlin = TimeZone(identifier: "Europe/Berlin")!
    let now = moment("2026-10-24T08:00:00Z")
    let calendars = [
      AgendaCalendar(id: "home", name: "Home", account: "iCloud"),
      AgendaCalendar(id: "one", name: "Study", account: "first@example.com"),
      AgendaCalendar(id: "two", name: "Study", account: "second@example.com"),
    ]
    func event(_ id: String, _ start: String, _ end: String, in calendar: String = "home") -> AgendaEvent {
      AgendaEvent(id: id, calendar: calendar, title: id, start: moment(start), end: moment(end))
    }
    func build(_ list: [AgendaEvent], ticked: Set<String> = ["home", "one"], zone: TimeZone? = nil, now at: Date? = nil) -> [[String: Any]] {
      events(Agenda.document(now: at ?? now, zone: zone ?? berlin, calendars: calendars, ticked: ticked, events: list))
    }

    // Nothing ticked sends nothing. Unticked calendars never leave the Mac.
    let mixed = [event("a", "2026-10-24T09:00:00Z", "2026-10-24T10:00:00Z"),
                 event("secret", "2026-10-24T09:00:00Z", "2026-10-24T10:00:00Z", in: "two")]
    let none = Agenda.document(now: now, zone: berlin, calendars: calendars, ticked: [], events: mixed)
    precondition(events(none).isEmpty && (read(none)["calendars"] as! [Any]).isEmpty)
    let some = Agenda.document(now: now, zone: berlin, calendars: calendars, ticked: ["home", "one"], events: mixed)!
    precondition(events(some).count == 1 && (read(some)["calendars"] as! [Any]).count == 2)
    precondition(!String(decoding: some, as: UTF8.self).contains("secret") && !String(decoding: some, as: UTF8.self).contains("second@"))

    // Cancelled, declined and distant events are left out, and so is
    // yesterday. Today's finished events stay until midnight in this zone.
    var cancelled = event("cancelled", "2026-10-24T09:00:00Z", "2026-10-24T10:00:00Z")
    cancelled.cancelled = true
    var declined = event("declined", "2026-10-24T09:00:00Z", "2026-10-24T10:00:00Z")
    declined.declined = true
    let kept = build([cancelled, declined, event("over", "2026-10-24T06:00:00Z", "2026-10-24T07:00:00Z"),
                      event("yesterday", "2026-10-23T20:00:00Z", "2026-10-23T22:00:00Z"),
                      event("overnight", "2026-10-23T21:00:00Z", "2026-10-23T22:01:00Z"),
                      event("far", "2026-11-07T00:00:00Z", "2026-11-07T01:00:00Z"),
                      event("last", "2026-11-06T22:59:00Z", "2026-11-06T23:30:00Z"),
                      event("running", "2026-10-24T07:00:00Z", "2026-10-24T09:00:00Z"),
                      event("instant", "2026-10-24T12:00:00Z", "2026-10-24T12:00:00Z")])
    precondition(kept.map { $0["title"] as! String } == ["overnight", "over", "running", "instant", "last"])

    // Occurrences share an identifier. The clock change on 25 October moves
    // the moment of a 10:00 class, and both stay separate events.
    var weekly = ["2026-10-24T08:00:00Z", "2026-10-25T09:00:00Z", "2026-10-26T09:00:00Z"].map {
      AgendaEvent(id: "class", calendar: "home", title: "Class", start: moment($0), end: moment($0).addingTimeInterval(3600))
    }
    weekly.append(weekly[0])
    let series = build(weekly)
    precondition(series.count == 3 && Set(series.map { $0["id"] as! String }).count == 3)
    precondition(series.map { $0["start"] as! Int } == weekly.prefix(3).map { Int($0.start.timeIntervalSince1970) })

    // One invitation in two accounts is one event, whichever comes first.
    // Its other occurrences, a renamed copy, a moved copy and an event with
    // the same words but no shared series all stay.
    func invite(_ calendar: String, _ start: String, title: String = "Call", series: String? = "invite") -> AgendaEvent {
      AgendaEvent(id: calendar + "-id", calendar: calendar, title: title, start: moment(start),
                  end: moment(start).addingTimeInterval(3600), series: series)
    }
    let first = "2026-10-24T09:00:00Z", second = "2026-10-25T09:00:00Z"
    let pair = [invite("home", first), invite("one", first)]
    let once = build(pair), again = build(pair.reversed())
    precondition(once.count == 1 && once[0]["id"] as! String == again[0]["id"] as! String)
    precondition(build([pair[1]], ticked: ["one"]).count == 1)
    // The copy that is left out is named, so hiding one calendar on the desk
    // does not hide a meeting that another shown calendar holds.
    let holders = Set([once[0]["calendar"] as! String] + (once[0]["also"] as? [String] ?? []))
    precondition(holders == [Agenda.key("home"), Agenda.key("one")])
    precondition(NSArray(array: once).isEqual(to: again))
    precondition(build([pair[1]], ticked: ["one"])[0]["also"] == nil)
    // Every occurrence keeps the same calendar, or a daily one would show twice.
    let daily = (0..<8).flatMap { day in ["home", "one"].map { calendar -> AgendaEvent in
      var copy = invite(calendar, first)
      copy = AgendaEvent(id: copy.id, calendar: calendar, title: "Renew", start: copy.start.addingTimeInterval(Double(day) * 86400),
                         end: copy.start.addingTimeInterval(Double(day + 10) * 86400), series: "daily", allDay: true)
      return copy
    } }
    let kept8 = build(daily)
    precondition(kept8.count == 8 && Set(kept8.map { $0["calendar"] as! String }).count == 1)
    precondition(build(pair + [invite("home", second), invite("one", second)]).count == 2)
    precondition(build([pair[0], invite("one", first, title: "My call")]).count == 2)
    precondition(build([pair[0], invite("one", "2026-10-24T10:00:00Z")]).count == 2)
    precondition(build([invite("home", first, series: nil), invite("one", first, series: nil)]).count == 2)
    precondition(build([invite("home", first, series: ""), invite("one", first, series: "")]).count == 2)
    var refused = pair[0]
    refused.declined = true
    precondition(build([refused, pair[1]]).count == 1)

    // A whole day keeps its date in any zone, over a 25 hour day, and with
    // either way of writing its last moment.
    let day = Int(moment("2026-10-25T00:00:00Z").timeIntervalSince1970)
    for end in ["2026-10-25T22:59:59Z", "2026-10-25T23:00:00Z"] {
      var whole = event("holiday", "2026-10-24T22:00:00Z", end)
      whole.allDay = true
      let row = build([whole])[0]
      precondition(row["start"] as! Int == day && row["end"] as! Int == day + 86400 && row["allDay"] as! Bool)
    }
    for name in ["Pacific/Kiritimati", "Pacific/Pago_Pago", "Asia/Kolkata", "America/New_York"] {
      let zone = TimeZone(identifier: name)!
      var local = Calendar(identifier: .gregorian)
      local.timeZone = zone
      let start = local.date(from: DateComponents(year: 2026, month: 10, day: 25))!
      let whole = AgendaEvent(id: "trip", calendar: "home", title: "Trip", start: start,
                              end: local.date(byAdding: .day, value: 2, to: start)!, allDay: true)
      let row = build([whole], zone: zone, now: start.addingTimeInterval(23 * 3600))[0]
      precondition(row["start"] as! Int == day && row["end"] as! Int == day + 2 * 86400)
    }

    // Titles become one bounded line. Emoji are never cut in half.
    precondition(Agenda.line(" a\n\tb\u{7}c ", max: 60, empty: "x") == "a b c")
    precondition(Agenda.line(nil, max: 60, empty: "Untitled") == "Untitled" && Agenda.line(" \n", max: 60, empty: "Untitled") == "Untitled")
    let family = String(repeating: "👩‍👩‍👧", count: 40)
    let short = Agenda.line(family, max: 60, empty: "x")
    precondition(short.utf16.count <= 60 && short.dropLast().allSatisfy { $0 == "👩‍👩‍👧" } && short.last == "…")
    precondition(Agenda.line(String(repeating: "x", count: 60), max: 60, empty: "") == String(repeating: "x", count: 60))

    // The largest copy still fits, and each copy is newer than the last.
    let crowd = (0..<400).map { index in
      AgendaEvent(id: "\(index)", calendar: "home", title: String(repeating: "\"\u{4e16}", count: 90),
                  start: now.addingTimeInterval(Double(index)), end: now.addingTimeInterval(9000))
    }
    let full = Agenda.document(now: now, zone: berlin, calendars: calendars, ticked: ["home"], events: crowd, after: Int(now.timeIntervalSince1970))
    precondition(events(full).count == 300 && read(full)["asof"] as! Int == Int(now.timeIntervalSince1970) + 1)

    // A crowded morning never pushes out what is still to come.
    let morning = (0..<400).map { index in
      AgendaEvent(id: "m\(index)", calendar: "home", title: "Past \(index)", start: now.addingTimeInterval(Double(index) - 5000),
                  end: now.addingTimeInterval(Double(index) - 4500))
    }
    let busy = build(morning + [event("next", "2026-10-24T12:00:00Z", "2026-10-24T13:00:00Z")]).map { $0["title"] as! String }
    precondition(busy.count == 300 && busy.last == "next" && busy.first == "Past 101" && !busy.contains("Past 100"))
    // Ending exactly now is finished. An instant at this moment is not.
    let edge = build([event("ends", "2026-10-24T07:00:00Z", "2026-10-24T08:00:00Z"), event("instant", "2026-10-24T08:00:00Z", "2026-10-24T08:00:00Z")]
      + crowd.suffix(299)).map { $0["title"] as! String }
    precondition(edge.count == 300 && edge.contains("instant") && !edge.contains("ends"))
    // With no room to spare, the instant still comes before the last of them.
    let packed = build([event("instant", "2026-10-24T08:00:00Z", "2026-10-24T08:00:00Z")] + crowd.suffix(300)).map { $0["title"] as! String }
    precondition(packed.count == 300 && packed.contains("instant"))
    // Late on a 25 hour day the first event is over a day old. Readers would
    // refuse the whole copy, so it is left out.
    let long = build([event("early", "2026-10-24T22:00:00Z", "2026-10-24T22:15:00Z"), event("late", "2026-10-25T20:00:00Z", "2026-10-25T21:00:00Z")],
                     now: moment("2026-10-25T22:45:00Z"))
    precondition(long.map { $0["title"] as! String } == ["late"])

    precondition(Agenda.stamp(now: now, after: Int(now.timeIntervalSince1970) + 3600) == Int(now.timeIntervalSince1970))

    try socketCheck(some)

    // Lets a reviewer pass a real mapping result to the Go validator.
    if CommandLine.arguments.count == 2 {
      let today = Date()
      let sample = (0..<20).map {
        AgendaEvent(id: "s", calendar: "one", title: "Sample \($0)", start: today.addingTimeInterval(Double($0) * 43200),
                    end: today.addingTimeInterval(Double($0) * 43200 + 1800), allDay: $0 % 5 == 0)
      }
      try Agenda.document(now: today, zone: .current, calendars: calendars, ticked: ["one", "two"], events: sample)!
        .write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
    }
    print("Calendar choice, dates, clock changes, limits and socket request passed")
  }

  static func socketCheck(_ body: Data) throws {
    let file = "/tmp/agenda-\(getpid()).sock"
    precondition(!DeskSocket.put("/agenda", body, socket: file))
    precondition(!DeskSocket.put("/agenda", body, socket: String(repeating: "x", count: 200)))
    var address = sockaddr_un()
    address.sun_family = sa_family_t(AF_UNIX)
    withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: Array(file.utf8)) }
    let server = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
    defer { close(server); unlink(file) }
    let ready = withUnsafePointer(to: &address) {
      $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(server, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
    }
    precondition(ready == 0 && listen(server, 2) == 0)
    for (status, expected) in [("204 No Content", true), ("422 Unprocessable Entity", false)] {
      let done = DispatchSemaphore(value: 0)
      var received = Data()
      DispatchQueue.global().async {
        let client = accept(server, nil, nil)
        var chunk = [UInt8](repeating: 0, count: 65536)
        while received.range(of: body) == nil {
          let count = recv(client, &chunk, chunk.count, 0)
          if count <= 0 { break }
          received.append(contentsOf: chunk.prefix(count))
        }
        let reply = Array("HTTP/1.1 \(status)\r\n\r\n".utf8)
        _ = send(client, reply, reply.count, 0)
        close(client)
        done.signal()
      }
      precondition(DeskSocket.put("/agenda", body, socket: file) == expected)
      done.wait()
      let text = String(decoding: received, as: UTF8.self)
      precondition(text.hasPrefix("PUT /agenda HTTP/1.1\r\n") && text.contains("Content-Length: \(body.count)\r\n"))
    }
  }
}
