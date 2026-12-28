import AppKit
import EventKit

// Drives the real tick boxes with synthetic calendars. EventKit is never opened,
// no window appears, and the choices live in the folder given by the build.
@main
struct TestCalendars {
  @MainActor static func main() {
    let folder = CommandLine.arguments[1]
    try! FileManager.default.createDirectory(atPath: folder, withIntermediateDirectories: false)
    var stores = 0
    func choices() -> UserDefaults {
      stores += 1
      return UserDefaults(suiteName: "\(folder)/\(stores)")!
    }
    let rows = ["home", "work"].map {
      Calendars.Row(id: $0, name: $0.capitalized, source: "1", account: "iCloud", color: .systemBlue)
    }
    var access = Calendars.Access.allowed, known = rows, accepts = true
    var mayRead = true
    var copies: [(calendars: [String], titles: [String])] = []
    var off: [Bool] = []
    func calendars(_ saved: UserDefaults) -> Calendars {
      Calendars(socket: { "synthetic" }, access: { access }, choices: saved, reader: { ticked, now in
        precondition(mayRead)
        // Offer every event, so the choice is also checked on the way out.
        return (known, known.map { AgendaEvent(id: $0.id, calendar: $0.id, title: "Secret " + $0.id,
                                        start: now.addingTimeInterval(60), end: now.addingTimeInterval(120)) })
      }, mayRead: { _ in mayRead }, put: { path, data, socket in
        precondition(path == "/agenda" && socket == "synthetic")
        let copy = try! JSONSerialization.jsonObject(with: data) as! [String: Any]
        DispatchQueue.main.sync {
          off.append(copy["off"] as? Bool == true)
          copies.append(((copy["calendars"] as! [[String: Any]]).map { $0["name"] as! String },
                         (copy["events"] as! [[String: Any]]).map { $0["title"] as! String }))
        }
        return accepts
      })
    }
    func wait(_ seconds: Double = 0.2) { RunLoop.main.run(until: Date().addingTimeInterval(seconds)) }
    func buttons(_ calendars: Calendars) -> [NSButton] { Calendars.buttons(calendars.window!.contentView!) }
    func box(_ calendars: Calendars, _ id: String) -> NSButton { buttons(calendars).first { $0.identifier?.rawValue == id }! }

    func waitForChoices(_ calendars: Calendars) {
      let ready = Date().addingTimeInterval(5)
      while buttons(calendars).count != 3 && Date() < ready { wait(0.02) }
      precondition(buttons(calendars).count == 3)
    }

    // Only full access can read.
    precondition(Calendars.access(.notDetermined) == .ask && Calendars.access(.denied) == .refused)
    precondition(Calendars.access(.restricted) == .refused)
    if #available(macOS 14.0, *) {
      precondition(Calendars.access(.fullAccess) == .allowed && Calendars.access(.writeOnly) == .refused)
    }

    // Nothing leaves this Mac before the first tick.
    let saved = choices()
    let first = calendars(saved)
    first.prepare()
    first.send()
    waitForChoices(first)
    precondition(copies.isEmpty)

    // A tick saves the choice and sends that calendar alone.
    let home = box(first, "home")
    precondition(first.window!.makeFirstResponder(home))
    home.performClick(nil)
    precondition(saved.stringArray(forKey: Calendars.choice) == ["home"])
    wait(1.2)
    precondition(copies.count == 1 && copies[0].calendars == ["Home"] && copies[0].titles == ["Secret home"])
    // The result changes the note only. The focused box is still the same one.
    let note = first.window!.contentView!.viewWithTag(Calendars.noteTag) as! NSTextField
    precondition(note.stringValue.hasPrefix("Desk updated"))
    precondition(box(first, "home") === home && first.window!.firstResponder === home)

    // A new calendar needs a rebuild. The focus returns to the same choice.
    known = rows + [Calendars.Row(id: "club", name: "Club", source: "1", account: "iCloud", color: .systemRed)]
    first.send()
    wait()
    precondition(box(first, "home") !== home && first.window!.firstResponder === box(first, "home"))
    precondition(box(first, "home").state == .on && box(first, "club").state == .off)
    let add = buttons(first).last!
    precondition(add.title == "Add account…" && first.window!.makeFirstResponder(add))
    known = rows
    first.send()
    wait()
    precondition(buttons(first).last! !== add && first.window!.firstResponder === buttons(first).last!)

    // A system rule pauses the read without withdrawing the last copy.
    let sent = copies.count
    mayRead = false
    first.send()
    wait()
    precondition(copies.count == sent && saved.stringArray(forKey: Calendars.choice) == ["home"])
    mayRead = true
    first.send()
    waitForChoices(first)
    precondition(copies.count == sent + 1 && copies.last?.titles == ["Secret home"])

    // Unticking the last calendar withdraws the copy once.
    copies = []
    box(first, "home").performClick(nil)
    wait(1.2)
    first.send()
    wait()
    precondition(copies.count == 1 && copies[0].calendars.isEmpty && copies[0].titles.isEmpty)
    precondition(saved.stringArray(forKey: Calendars.choice) == [])
    precondition(!off.contains(true)) // the person chose this

    // Losing access while open withdraws, whatever macOS calls the new state.
    for lost in [Calendars.Access.refused, .ask] {
      access = .allowed
      let saved = choices()
      saved.set(["home"], forKey: Calendars.choice)
      let open = calendars(saved)
      copies = []
      off = []
      open.send()
      wait()
      access = lost
      // A failed withdrawal is tried again.
      accepts = false
      open.send()
      wait()
      accepts = true
      open.send()
      wait()
      open.send()
      wait()
      precondition(copies.map(\.titles) == [["Secret home"], [], []] && copies[2].calendars.isEmpty)
      // The desk is told why its events are gone.
      precondition(off == [false, true, true])

      // The same loss while the app was closed.
      copies = []
      let reopened = calendars(saved)
      reopened.send()
      wait()
      precondition(reopened.window == nil && copies.count == 1 && copies[0].titles.isEmpty && copies[0].calendars.isEmpty && off.last == true)
      // Unticking after that is the person's choice, so the reason goes.
      saved.set([String](), forKey: Calendars.choice)
      reopened.send()
      wait()
      saved.set(["home"], forKey: Calendars.choice)
      precondition(copies.count == 2 && copies[1].calendars.isEmpty && off.last == false)
      copies.removeLast()
      precondition(saved.stringArray(forKey: Calendars.choice) == ["home"])
      // Someone who never chose has nothing to withdraw.
      let fresh = calendars(choices())
      fresh.send()
      wait()
      precondition(fresh.window == nil && copies.count == 1)
    }

    // Calendars that macOS has not loaded yet are not a withdrawal.
    access = .allowed
    known = []
    copies = []
    let early = choices()
    early.set(["home"], forKey: Calendars.choice)
    let loading = calendars(early)
    loading.send()
    wait()
    precondition(loading.window == nil && copies.isEmpty)
    // Once they had time to load, an empty list means the last one is gone.
    loading.grace = 0
    loading.send()
    wait()
    precondition(copies.count == 1 && copies[0].calendars.isEmpty)
    // Access is still on. Only the ticked calendar is gone.
    precondition(off.last == false)
    copies = []
    // CLI and window use the same saved IDs, even with duplicate labels.
    known = Calendars.label(["2", "1"].map {
      Calendars.Row(id: $0, name: "Study", source: $0, account: "Google", color: .systemBlue)
    })
    let cli = calendars(early)
    cli.prepare()
    var requests: [Calendars.Access] = []
    func command(_ action: String, _ target: String = "") -> [String: Any] {
      var result: [String: Any]?
      cli.command(action, target: target, request: { requests.append($0) }) { result = $0 }
      let deadline = Date().addingTimeInterval(2)
      while result == nil && Date() < deadline { wait(0.02) }
      return result!
    }
    precondition(command("share", "Study")["error"] as? String == "ambiguous")
    precondition(command("share", "other")["error"] as? String == "missing")
    precondition(early.stringArray(forKey: Calendars.choice) == ["home"])
    precondition(command("share", "Google (2)/Study")["access"] as? String == "allowed")
    precondition(box(cli, "2").state == .on && box(cli, "1").state == .off)
    precondition(early.stringArray(forKey: Calendars.choice) == ["2", "home"])
    let listed = command("list")["calendars"] as! [[String: Any]]
    precondition(listed.count == 2 && listed[1]["shared"] as? Bool == true)
    precondition(command("unshare", "2")["access"] as? String == "allowed")
    precondition(box(cli, "2").state == .off)
    cli.stop()
    for missing in [Calendars.Access.ask, .refused] {
      access = missing
      for action in ["status", "share", "unshare", "list", "allow"] {
        let reply = command(action, "2")
        precondition(reply["access"] as? String == missing.rawValue)
        if action == "status" {
          precondition(reply.count == 2 && reply["enabled"] as? Bool == true)
        } else {
          precondition(reply.count == 1)
        }
      }
    }
    cli.command("allow", until: .distantPast, request: { requests.append($0) }) {
      precondition($0["error"] as? String == "busy")
    }
    precondition(requests == [.ask, .refused] && early.stringArray(forKey: Calendars.choice) == ["home"])
    // A change notice reads again at once, but asks the accounts only once.
    let paced = calendars(choices())
    precondition(paced.due(1000) && !paced.due(1000.7) && !paced.due(1239) && paced.due(1240) && !paced.due(1300))
    access = .allowed
    let switched = calendars(choices())
    switched.prepare()
    switched.send()
    waitForChoices(switched)
    box(switched, "2").performClick(nil)
    var enabled: Bool?
    switched.command("status") { enabled = $0["enabled"] as? Bool }
    precondition(enabled == true)
    switched.command("disconnect") { _ in }
    switched.command("status") { enabled = $0["enabled"] as? Bool }
    precondition(enabled == false)
    box(switched, "2").performClick(nil)
    switched.command("status") { enabled = $0["enabled"] as? Bool }
    precondition(enabled == true)
    switched.stop()

    var prompt: [String] = []
    Reminders.command("allow", target: "", until: .distantFuture, access: .ask,
                      request: { prompt.append("prompt") }) {
      prompt.append($0["access"] as! String)
    }
    precondition(prompt == ["ask", "prompt"])
    print("Ticks, withdrawal, lost access and window focus passed")
  }
}
