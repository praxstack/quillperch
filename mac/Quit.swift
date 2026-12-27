import AppKit

// AppKit waits in a modal loop for exactly one answer. A slow save or an
// unanswered sheet must leave the desk open. A late callback cannot answer
// another request.
@MainActor
final class QuitRequest {
    private var reply: ((Bool) -> Void)?
    private var deadline: Timer?

    init(seconds: TimeInterval = 20, reply: @escaping (Bool) -> Void) {
        self.reply = reply
        let timer = Timer(timeInterval: seconds, repeats: false) { [weak self] _ in
            MainActor.assumeIsolated { self?.answer(false) }
        }
        deadline = timer
        RunLoop.main.add(timer, forMode: .common)
        RunLoop.main.add(timer, forMode: .modalPanel)
    }

    func answer(_ quit: Bool) {
        deadline?.invalidate()
        deadline = nil
        let send = reply
        reply = nil
        send?(quit)
    }
}
