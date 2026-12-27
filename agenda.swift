// macOS 14+. No Calendar writes. Only the interactive setup command asks for access.
import Foundation
import EventKit

@available(macOS 14.0, *)
func readAgenda() async throws {
    let store = EKEventStore()
    if CommandLine.arguments.dropFirst() == ["--authorize"] {
        guard try await store.requestFullAccessToEvents() else { exit(1) }
        print("Calendar access granted.")
        return
    }
    guard CommandLine.arguments.count == 1,
          EKEventStore.authorizationStatus(for: .event) == .fullAccess else { exit(1) }

    let calendars = store.calendars(for: .event)
    let now = Date()
    let local = Calendar.current
    guard !calendars.isEmpty,
          let until = local.date(byAdding: .day, value: 2, to: local.startOfDay(for: now))
    else { exit(1) }

    let predicate = store.predicateForEvents(withStart: now, end: until, calendars: calendars)
    var intervals = [[Int]]()
    for event in store.events(matching: predicate) {
        guard !event.isAllDay, event.status != .canceled, event.availability != .free,
              event.attendees?.contains(where: {
                  $0.isCurrentUser && $0.participantStatus == .declined
              }) != true else { continue }
        guard let start = event.startDate, let end = event.endDate else { exit(1) }
        if start < until && end > now && end > start {
            intervals.append([Int(max(start, now).timeIntervalSince1970), Int(min(end, until).timeIntervalSince1970)])
        }
    }
    guard EKEventStore.authorizationStatus(for: .event) == .fullAccess else { exit(1) }
    FileHandle.standardOutput.write(try JSONEncoder().encode(intervals))
}

if #available(macOS 14.0, *) {
    do { try await readAgenda() } catch { exit(1) }
} else { exit(1) }
