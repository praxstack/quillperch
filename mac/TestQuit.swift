import AppKit

@main
struct TestQuit {
    @MainActor static func main() {
        var replies: [Bool] = []
        let saved = QuitRequest { replies.append($0) }
        precondition(replies.isEmpty)
        saved.answer(true)
        saved.answer(false)
        let editing = QuitRequest { replies.append($0) }
        editing.answer(false)
        editing.answer(true)
        let stalled = QuitRequest(seconds: 0.01) { replies.append($0) }
        let end = Date().addingTimeInterval(0.1)
        while Date() < end && replies.count == 2 { RunLoop.main.run(mode: .modalPanel, before: end) }
        stalled.answer(true)
        precondition(replies == [true, false, false])
        print("Save, keep editing, timeout and late quit replies passed")
    }
}
