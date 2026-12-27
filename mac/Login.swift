import AppKit
import ServiceManagement

enum LoginState: CaseIterable {
    case off, on, approval, install, unavailable, unsupported

    var label: String {
        switch self {
        case .off: return "Off"
        case .on: return "On"
        case .approval: return "Needs Approval"
        case .install: return "Install First"
        case .unavailable: return "Unavailable"
        case .unsupported: return "Unsupported"
        }
    }
}

protocol LoginService {
    var state: LoginState { get }
    func change(_ enabled: Bool) throws
}

struct SystemLogin: LoginService {
    var state: LoginState {
        guard #available(macOS 13.0, *) else { return .unsupported }
        let parent = Bundle.main.bundleURL.deletingLastPathComponent().resolvingSymlinksInPath()
        let installed = FileManager.default.urls(for: .applicationDirectory, in: [.userDomainMask, .localDomainMask])
        guard installed.contains(where: { $0.resolvingSymlinksInPath().path == parent.path }) else {
            return .install
        }
        switch SMAppService.mainApp.status {
        case .notRegistered: return .off
        case .enabled: return .on
        case .requiresApproval: return .approval
        case .notFound: return .unavailable
        @unknown default: return .unavailable
        }
    }

    func change(_ enabled: Bool) throws {
        guard #available(macOS 13.0, *) else { throw CocoaError(.featureUnsupported) }
        if enabled { try SMAppService.mainApp.register() }
        else { try SMAppService.mainApp.unregister() }
    }
}

struct LoginControl {
    let service: LoginService
    var state: LoginState { service.state }

    func command(_ action: String) -> LoginState? {
        let before = state
        switch action {
        case "status": return before
        case "on" where before == .off, "off" where before == .on || before == .approval:
            guard apply(from: before, enable: action == "on") else { return nil }
            return state
        case "on", "off": return before
        default: return nil
        }
    }

    func apply(from previous: LoginState, enable: Bool) -> Bool {
        guard previous == state else { return false }
        if enable {
            guard previous == .off else { return false }
        } else {
            guard previous == .on || previous == .approval else { return false }
        }
        do { try service.change(enable) } catch { return false }
        let actual = state
        return enable ? actual == .on || actual == .approval : actual == .off
    }
}
