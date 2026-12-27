import AppKit
import EventKit

// Only "allow" may prompt. A completion must still belong to the chosen list.
enum Reminders {
    static func command(_ action: String, target: String, until: Date,
                        access: Calendars.Access = Calendars.access(EKEventStore.authorizationStatus(for: .reminder)),
                        request: (() -> Void)? = nil,
                        reply: @escaping ([String: Any]) -> Void) {
        guard Date() < until else { reply(["error": "busy"]); return }
        if access != .allowed {
            if action == "allow" && access == .ask {
                reply(["access": "ask"])
                if let request { request(); return }
                let store = EKEventStore()
                let done: (Bool, Error?) -> Void = { _, _ in _ = store }
                if #available(macOS 14.0, *) { store.requestFullAccessToReminders(completion: done) }
                else { store.requestAccess(to: .reminder, completion: done) }
                return
            }
            if action == "allow", let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Reminders") {
                NSWorkspace.shared.open(url)
            }
            reply(["access": access.rawValue])
            return
        }
        DispatchQueue.global(qos: .userInitiated).async {
            let store = EKEventStore()
            let lists = store.calendars(for: .reminder).filter { $0.allowsContentModifications }
            switch action {
            case "allow", "list":
                reply(["access": "allowed", "choices": lists.map {
                    ["id": $0.calendarIdentifier, "name": $0.title, "account": $0.source?.title ?? ""]
                }])
            case "items":
                guard let list = lists.first(where: { $0.calendarIdentifier == target }) else {
                    reply(["error": "missing"]); return
                }
                let predicate = store.predicateForIncompleteReminders(withDueDateStarting: nil, ending: nil, calendars: [list])
                store.fetchReminders(matching: predicate) { rows in
                    _ = store
                    guard let rows else { reply(["error": "busy"]); return }
                    reply(["access": "allowed", "items": rows.map {
                        ["id": $0.calendarItemIdentifier, "name": Agenda.line($0.title, max: 512, empty: "Reminder")]
                    }])
                }
            case "complete":
                guard Date() < until else { reply(["error": "busy"]); return }
                guard let ids = try? JSONDecoder().decode([String].self, from: Data(target.utf8)),
                      ids.count == 2, let item = store.calendarItem(withIdentifier: ids[1]) as? EKReminder,
                      item.calendar.calendarIdentifier == ids[0] else {
                    reply(["error": "missing"]); return
                }
                do {
                    if !item.isCompleted {
                        item.isCompleted = true
                        try store.save(item, commit: true)
                    }
                    reply(["access": "allowed"])
                } catch { reply(["error": "busy"]) }
            default: reply(["error": "invalid"])
            }
        }
    }
}
