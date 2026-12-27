import AppKit

// Drives the real window with made-up answers. No window appears, no helper
// runs and nothing listens.
@main
struct TestPairKindle {
  @MainActor static func main() {
    var asked: [[String: String]] = []
    var held: [(PairKindle.Reply?) -> Void] = []
    var agrees = false
    let pair = PairKindle(ask: { asked.append($0); held.append($1) }, confirm: { $1(agrees) })
    func answer(_ json: String?) {
      held.removeFirst()(json.map { try! JSONDecoder().decode(PairKindle.Reply.self, from: Data($0.utf8)) })
    }
    func views(_ view: NSView) -> [NSView] { [view] + view.subviews.flatMap(views) }
    func texts() -> String {
      views(pair.window!.contentView!).compactMap { ($0 as? NSTextField)?.stringValue }.joined(separator: "\n")
    }
    func button(_ title: String) -> NSButton? {
      views(pair.window!.contentView!).compactMap { $0 as? NSButton }.first { $0.title == title }
    }
    func fits() {
      let content = pair.window!.contentView!
      content.layoutSubtreeIfNeeded()
      for view in views(content) where view is NSTextField || view is NSButton {
        precondition(content.bounds.insetBy(dx: -1, dy: -1).contains(view.convert(view.bounds, to: content)), "cut")
      }
    }
    let waiting = #"{"id":"a1","state":"waiting","message":"Type this code.","seconds":299,"codes":[{"digits":"007123456","network":"192.168.1.x"}]}"#

    precondition(PairKindle.grouped("00515123456") == "005 151 234 56" && PairKindle.grouped("") == "")
    precondition(PairKindle.left(299).contains("5 min") && PairKindle.left(59).contains("Less than"))

    // The code is large, with its network and time.
    pair.prepare()
    precondition(asked == [["action": "start"]])
    pair.poll() // nothing to ask about yet
    precondition(asked.count == 1)
    answer(waiting)
    precondition(texts().contains("007 123 456") && texts().contains("192.168.1.x") && texts().contains("5 min left"))
    fits()
    // A passing second redraws the time only.
    let cancel = button("Cancel")!
    pair.poll()
    pair.poll() // one question at a time
    precondition(asked.count == 2 && asked[1] == ["action": "status", "id": "a1"])
    answer(waiting.replacingOccurrences(of: "299", with: "50"))
    precondition(button("Cancel") === cancel && texts().contains("Less than a minute"))
    pair.poll()
    answer(#"{"id":"a1","state":"ended","reason":"wrong","message":"Three wrong codes were typed."}"#)
    precondition(texts().contains("Three wrong") && !texts().contains("007"))
    fits()
    pair.poll()
    precondition(asked.count == 3)

    precondition(pair.awake == nil)

    // A new code. The old one is stopped first, in case the helper kept it.
    button("Get a New Code")!.performClick(nil)
    precondition(asked.last == ["action": "stop", "id": "a1"])
    answer(nil)
    precondition(asked.last == ["action": "start"])
    answer(waiting.replacingOccurrences(of: "a1", with: "a2"))
    precondition(pair.awake != nil)
    // One missed answer leaves the code alone. Several in a row do not.
    precondition(PairKindle.mayMiss > 0)
    for _ in 0..<PairKindle.mayMiss { pair.poll(); answer(nil) }
    precondition(texts().contains("007 123 456"))
    pair.poll()
    answer(waiting.replacingOccurrences(of: "a1", with: "a2"))
    for _ in 0..<PairKindle.mayMiss { pair.poll(); answer(nil) }
    precondition(texts().contains("007 123 456"))
    pair.poll()
    answer(nil)
    precondition(texts().contains("did not answer") && pair.awake == nil)
    button("Get a New Code")!.performClick(nil)
    precondition(asked.last == ["action": "stop", "id": "a2"])
    answer(nil)
    answer(waiting.replacingOccurrences(of: "a1", with: "a2"))

    // Closing stops it and forgets the digits.
    pair.windowWillClose(Notification(name: NSWindow.willCloseNotification))
    precondition(asked.last == ["action": "stop", "id": "a2"] && !texts().contains("007"))
    precondition(pair.awake == nil)
    answer(nil)
    pair.poll()
    precondition(asked.last?["action"] == "stop")

    // Closed before the code arrived: that code is stopped as well.
    pair.prepare()
    pair.windowWillClose(Notification(name: NSWindow.willCloseNotification))
    answer(waiting.replacingOccurrences(of: "a1", with: "a3"))
    precondition(asked.last == ["action": "stop", "id": "a3"] && !texts().contains("007"))
    held = []

    // An existing pairing goes only after a clear yes.
    pair.prepare()
    answer(#"{"error":"This Mac is already paired with a Kindle.","reason":"paired"}"#)
    precondition(texts().contains("already paired") && button("Get a New Code") == nil)
    let before = asked.count
    button("Unpair…")!.performClick(nil)
    precondition(asked.count == before)
    agrees = true
    button("Unpair…")!.performClick(nil)
    precondition(asked.last == ["action": "unpair"])
    answer(#"{"state":"unpaired","message":"Unpaired."}"#)
    precondition(asked.last == ["action": "start"])

    // Two networks, one code each. Then success.
    answer(#"{"id":"a4","state":"waiting","message":"Type this code.","seconds":200,"codes":[{"digits":"007123456","network":"192.168.1.x"},{"digits":"00515123456","network":"10.1.0.0/16"}]}"#)
    precondition(texts().contains("If the Kindle is on 10.1.0.0/16") && texts().contains("005 151 234 56"))
    fits()
    // The code was right. Return or the red button here used to throw away the
    // Mac's half, and leave the Kindle paired with nothing.
    pair.poll()
    answer(#"{"id":"a4","state":"finishing","message":"The code is right. Finishing on both devices."}"#)
    precondition(!button("Cancel")!.isEnabled && button("Cancel")!.keyEquivalent == "")
    let finishing = asked.count
    pair.window!.performClose(nil)
    precondition(asked.count == finishing && texts().contains("Finishing"))
    fits()
    pair.poll()
    answer(#"{"id":"a4","state":"paired","message":"Paired."}"#)
    precondition(button("Done") != nil && !texts().contains("007"))
    fits()
    pair.window!.close()
    held = []

    // No answer, and a desk that cannot be read.
    pair.prepare()
    answer(nil)
    precondition(texts().contains("did not answer"))
    button("Get a New Code")!.performClick(nil)
    answer(#"{"error":"recovery"}"#)
    precondition(texts().contains("Open your desk first"))

    // The answer to a start was lost, so the helper still holds that code. The
    // window waits for it to end without a word.
    let busy = #"{"error":"A pairing code is already on the screen.","reason":"busy"}"#
    button("Get a New Code")!.performClick(nil)
    answer(nil)
    button("Get a New Code")!.performClick(nil)
    for _ in 0..<3 {
      answer(busy)
      precondition(texts().contains("Getting a code") && !texts().contains("already on") && held.isEmpty && pair.awake != nil)
      pair.poll()
      precondition(asked.last == ["action": "start"] && held.count == 1)
    }
    answer(waiting)
    precondition(texts().contains("007 123 456"))
    pair.windowWillClose(Notification(name: NSWindow.willCloseNotification))
    held = []
    // A code that someone else shows is reported at once, and waiting ends.
    pair.prepare()
    answer(busy)
    precondition(texts().contains("already on"))
    button("Get a New Code")!.performClick(nil)
    answer(nil)
    button("Get a New Code")!.performClick(nil)
    for _ in 0..<PairKindle.maxTries { answer(busy); pair.poll() }
    answer(busy)
    precondition(texts().contains("already on"))
    print("The pairing window shows, renews, stops and forgets its code")
  }
}
