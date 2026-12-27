import Foundation

// No test may touch the user's login items.
private final class FakeLogin: LoginService {
    var state: LoginState = .off
    var calls: [Bool] = []
    var response: LoginState = .on
    var denied = false
    func change(_ enabled: Bool) throws {
        calls.append(enabled)
        if denied { throw CocoaError(.fileWriteNoPermission) }
        state = response
    }
}

@main
struct TestLogin {
    static func main() {
        let fake = FakeLogin()
        let login = LoginControl(service: fake)
        for state in LoginState.allCases {
            fake.state = state
            precondition(login.state == state && !state.label.isEmpty)
        }
        precondition(fake.calls.isEmpty)
        for state in [LoginState.install, .unavailable, .unsupported] {
            fake.state = state
            precondition(!login.apply(from: state, enable: true))
            precondition(!login.apply(from: state, enable: false))
        }
        fake.state = .off
        precondition(!login.apply(from: .on, enable: false)) // Changed in Settings.
        precondition(!login.apply(from: .off, enable: false))
        precondition(fake.calls.isEmpty)
        fake.response = .approval
        precondition(login.apply(from: .off, enable: true))
        precondition(login.state == .approval && !login.apply(from: .approval, enable: true))
        fake.response = .off
        precondition(login.apply(from: .approval, enable: false))
        fake.denied = true
        precondition(!login.apply(from: .off, enable: true) && login.state == .off)
        fake.denied = false
        precondition(!login.apply(from: .off, enable: true)) // OS did not apply change.
        fake.response = .on
        precondition(login.apply(from: .off, enable: true))
        fake.response = .off
        precondition(login.apply(from: .on, enable: false))
        precondition(fake.calls == [true, false, true, true, true, false])
        precondition(login.command("status") == .off && login.command("off") == .off)
        fake.response = .approval
        precondition(login.command("on") == .approval && login.command("on") == .approval)
        fake.response = .off
        precondition(login.command("off") == .off && login.command("bad") == nil)
        precondition(fake.calls.suffix(2) == [true, false])
        print("Login state, consent, revocation, refusal and readback passed")
    }
}
