import AppKit
import UniformTypeIdentifiers

struct DeskPreview: Decodable {
    let Digest, Day, Today: String
    let SavedMs: Int64

    var backupDate: String {
        guard SavedMs > 0 else { return "Backup time unknown" }
        return "Exported " + DateFormatter.localizedString(
            from: Date(timeIntervalSince1970: Double(SavedMs) / 1000),
            dateStyle: .medium, timeStyle: .short)
    }

    let Priorities, Entries, Cards, Minutes, Events, Drafts, Seconds: Int
    let Pictures, MissingPictures: Int
    let Legacy, Interrupted, Rest: Bool

    // Say what is not in the file, in the save, check and restore dialogs.
    var pictures: String {
        let count = { (n: Int) in "\(n) \(n == 1 ? "picture" : "pictures")" }
        var lines: [String] = []
        if Pictures > 0 { lines.append(count(Pictures) + " included") }
        if MissingPictures > 0 {
            lines.append("Not included: \(count(MissingPictures)) that this desk lists. A restored copy will show a stand-in")
        }
        return lines.isEmpty ? "No pictures of your own" : lines.joined(separator: "\n")
    }

    var summary: String {
        let kind = Rest ? "Break" : "Focus"
        let timer: String
        if Interrupted && Legacy {
            timer = "The browser clock cannot be verified. The timer will stop and reset to its preset."
        } else if Interrupted {
            timer = Seconds > 0 ? "\(kind) will be paused with \(Seconds) seconds left at backup time." :
                "The timer had elapsed. No new study minutes will be added."
        } else {
            timer = "\(kind) is stopped with \(Seconds) seconds left."
        }
        let origin = Legacy ? "Browser export · No original checksum" : "Offline backup · Checksum verified"
        return """
        \(origin)
        \(backupDate) · Desk day \(Day)
        \(Priorities) priorities · \(Entries) journal entries · \(Minutes) study minutes
        \(Cards) personal cards · \(Events) events · \(Drafts) drafts
        \(pictures)

        \(timer) No alarm will start.

        Opening the copy applies the current date and any due plan. The original files stay unchanged.
        """
    }
}

enum TransferError: Error { case failed }

struct Recovery {
    let root: URL
    let helper: URL
    var original: URL { root.appendingPathComponent("desk") }

    func run(_ args: [String]) throws -> Data {
        let task = Process()
        let output = Pipe()
        task.executableURL = helper
        task.arguments = args
        task.standardOutput = output
        task.standardError = FileHandle.nullDevice
        task.standardInput = FileHandle.nullDevice
        try task.run()
        DispatchQueue.global().asyncAfter(deadline: .now()+15) {
            if task.isRunning { task.terminate() }
        }
        let result = output.fileHandleForReading.readDataToEndOfFile()
        task.waitUntilExit()
        guard task.terminationStatus == 0 else { throw TransferError.failed }
        return result
    }

    func preview(_ file: URL) throws -> DeskPreview {
        let data = try run(["-transfer", "preview", "-file", file.path])
        return try JSONDecoder().decode(DeskPreview.self, from: data)
    }

    func export(_ desk: URL, to folder: URL) throws -> URL {
        let file = folder.appendingPathComponent("Quillperch-\(stamp()).json")
        _ = try run(["-transfer", "export", "-store", desk.path, "-file", file.path])
        return file
    }

    func salvage(_ source: URL, to folder: URL) throws -> URL {
        let file = folder.appendingPathComponent("Recovered-Desk-\(stamp()).json")
        _ = try run(["-transfer", "salvage", "-store", source.path, "-file", file.path])
        return file
    }

    private func readerTarget(in folder: URL) throws -> URL {
        let values = try folder.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey])
        guard values.isDirectory == true, values.isSymbolicLink == false else { throw TransferError.failed }
        let names = try FileManager.default.contentsOfDirectory(atPath: folder.path)
        guard !names.contains(where: { ["state.a", "state.b", "display.pending"].contains($0.lowercased()) }) else {
            throw TransferError.failed
        }
        return folder.appendingPathComponent("Reader Copy \(stamp())")
    }

    func emptyReaderCopy(in folder: URL) throws -> URL {
        let target = try readerTarget(in: folder)
        _ = try run(["-new-reader-copy", target.path])
        return target
    }

    func restore(_ file: URL, preview: DeskPreview, correctDate: Bool = false,
                 readerFolder: URL? = nil) throws -> URL {
        let target: URL
        if let folder = readerFolder {
            target = try readerTarget(in: folder)
        } else {
            target = root.appendingPathComponent("Restored \(stamp())")
        }
        let mode = correctDate ? "restore-current" : "restore"
        let approval = correctDate ? preview.Digest + ":" + preview.Today : preview.Digest
        _ = try run(["-transfer",mode,"-store",target.path,"-file",file.path,"-expected",approval])
        return target
    }

    private func stamp() -> String {
        let date = DateFormatter()
        date.locale = Locale(identifier: "en_US_POSIX")
        date.dateFormat = "yyyy-MM-dd HH.mm.ss"
        return date.string(from: Date()) + "-" + UUID().uuidString.prefix(6)
    }

    static func isReviewImage(_ url: URL) -> Bool {
        let names = url.standardizedFileURL.pathComponents
        let volume = try? url.resourceValues(forKeys: [.volumeIsReadOnlyKey])
        return volume?.volumeIsReadOnly == true || names.contains("AppTranslocation") ||
            (names.count >= 4 && names[1] == "Volumes" && (names[2].hasPrefix("Quillperch") || names[2].hasPrefix("Pixel Companion Pilot")))
    }

    var version: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "unknown"
    }

    func reviewImage() {
        let alert = NSAlert()
        alert.messageText = "Quillperch \(version)"
        alert.informativeText = """
        To install, quit and drag the app to Applications in Finder.

        Updating? Back up each desk with your current app first. Check a backup with this version before replacing anything. The check runs on a temporary copy and then quits.
        """
        alert.addButton(withTitle: "Quit")
        alert.addButton(withTitle: "Check Backup…")
        if alert.runModal() == .alertSecondButtonReturn { chooseCheck() }
    }

    // The helper binds restore to the preview digest, then reopens the new
    // store and compares its entire payload with the expected paused copy.
    func testRestore(_ file: URL, info: DeskPreview, parent: URL) throws {
        let scratch = parent.appendingPathComponent("Pixel-check-" + UUID().uuidString)
        let manager = FileManager.default
        try manager.createDirectory(at: scratch, withIntermediateDirectories: false,
                                    attributes: [.posixPermissions: 0o700])
        do {
            let isolated = Recovery(root: scratch, helper: helper)
            _ = try isolated.restore(file, preview: info)
        } catch {
            try manager.removeItem(at: scratch)
            throw error
        }
        try manager.removeItem(at: scratch)
    }

    func chooseCheck() {
        let picker = NSOpenPanel()
        picker.title = "Check a backup with Quillperch " + version
        picker.message = "Select a private JSON export. A temporary restore tests this file only. No desk will be replaced."
        picker.allowedContentTypes = [.json]
        picker.prompt = "Check Backup"
        guard picker.runModal() == .OK, let file = picker.url else { return }
        let result = NSAlert()
        result.addButton(withTitle: "Done")
        let title = file.lastPathComponent + " · Quillperch " + version
        guard let info = try? preview(file) else {
            result.messageText = "Could not read or verify this backup"
            result.informativeText = title + "\n\nKeep the current app and desk. Check file access and choose an intact Quillperch export. If needed, make another backup with the previous app."
            result.runModal()
            return
        }
        if info.Legacy || info.Day > info.Today || Double(info.SavedMs) / 1000 > Date().timeIntervalSince1970 + 60 {
            result.messageText = info.Legacy ? "Browser export, no backup checksum" : "Check the Mac date"
            result.informativeText = title + "\n\n" + (info.Legacy
                ? "Use Restore as New Desk to review this browser export. For an update, use File → Back Up Desk in the current app first."
                : "The backup is ahead of this Mac. Check the clock and export again before updating.")
        } else {
            do {
                try testRestore(file, info: info, parent: FileManager.default.temporaryDirectory)
                result.messageText = "Backup passed the restore check"
                result.informativeText = title + "\n" + info.backupDate + """
                \n\(info.Priorities) priorities · \(info.Entries) journal entries · \(info.Cards) cards
                \(info.Events) events · \(info.Drafts) drafts · \(info.Minutes) study minutes
                \(info.pictures)

                The checksum matched. This version reopened a temporary desk and compared its contents, then removed the copy. Later edits may be missing.

                Keep the prior app and its matching backup together. To roll back, use that version’s Restore as New Desk with that backup.
                """
            } catch {
                result.messageText = "Checksum passed, restore check incomplete"
                result.informativeText = title + "\n\nKeep the current app and original desk. Check free space and file access, then retry with a fresh export. Do not replace the app yet."
            }
        }
        result.runModal()
    }

    func verifyRoundTrip(_ desk: URL) throws {
        let file = try export(desk, to: root)
        let check = try preview(file)
        guard check.Priorities == 1, !check.Legacy, check.SavedMs > 0,
              Self.isReviewImage(URL(fileURLWithPath: "/Volumes/Quillperch 1/Quillperch.app")),
              !Self.isReviewImage(URL(fileURLWithPath: "/Applications/Quillperch.app")) else {
            throw TransferError.failed
        }
        let originalBytes = try Data(contentsOf: file)
        let contents = { try FileManager.default.contentsOfDirectory(atPath: self.root.path).sorted() }
        let beforeCheck = try contents()
        try testRestore(file, info: check, parent: root)
        guard try contents() == beforeCheck, try Data(contentsOf: file) == originalBytes else { throw TransferError.failed }
        let bad = root.appendingPathComponent("invalid.json")
        try Data("{}".utf8).write(to: bad)
        let beforeFailure = try contents()
        guard (try? testRestore(bad, info: check, parent: root)) == nil,
              try contents() == beforeFailure else { throw TransferError.failed }
        print("Backup check reopened a temporary desk, rejected changed input and cleaned both attempts")
        let copy = try restore(file, preview: check)
        let reopened = try preview(export(copy, to: root))
        guard reopened.Priorities == check.Priorities, reopened.Day == check.Day,
              reopened.Minutes == check.Minutes else { throw TransferError.failed }
        let usb = root.appendingPathComponent("Test USB")
        try FileManager.default.createDirectory(at: usb, withIntermediateDirectories: false)
        let blank = try emptyReaderCopy(in: usb)
        let empty = try preview(export(blank, to: root))
        guard empty.Priorities == 0, empty.Entries == 0, empty.Cards == 0,
              empty.Minutes == 0, empty.Events == 0, empty.Drafts == 0,
              !empty.Interrupted, empty.Seconds == 1500, !empty.Legacy,
              (try? emptyReaderCopy(in: blank)) == nil else { throw TransferError.failed }
        print("Independent blank reader copy reopened with no personal records")
        let staged = try restore(file, preview: check, readerFolder: usb)
        let before = try Data(contentsOf: staged.appendingPathComponent("state.A"))
        let readerBackup = try export(staged, to: root)
        let checked = try preview(readerBackup)
        guard checked.Priorities == check.Priorities, checked.Day == check.Day,
              checked.Minutes == check.Minutes, staged.lastPathComponent.hasPrefix("Reader Copy "),
              staged.deletingLastPathComponent().path == usb.path,
              try Data(contentsOf: staged.appendingPathComponent("state.A")) == before else {
            throw TransferError.failed
        }
        guard (try? restore(file, preview: check, readerFolder: staged)) == nil else {
            throw TransferError.failed
        }
        // This method runs only in the synthetic smoke-test directory.
        let slot = copy.appendingPathComponent("state.B")
        let damaged = Data("synthetic damage".utf8)
        try damaged.write(to: slot)
        let recovered = try preview(salvage(copy, to: root))
        guard recovered.Priorities == check.Priorities,
              try Data(contentsOf: slot) == damaged else { throw TransferError.failed }
    }

    func chooseRestore(forReader: Bool = false) throws -> URL? {
        let picker = NSOpenPanel()
        picker.title = "Choose a private backup or browser export"
        picker.allowedContentTypes = [.json]
        picker.allowsMultipleSelection = false
        guard picker.runModal() == .OK, let file = picker.url else { return nil }
        let info = try preview(file)
        let alert = NSAlert()
        let future = info.Day > info.Today
        alert.messageText = forReader ? "Create a separate reader copy?" : "Restore as a separate desk?"
        alert.informativeText = info.summary
        if forReader {
            alert.informativeText += "\n\nChoose a private folder or USB drive next. The copy is unencrypted. This does not install or activate it."
        }
        if future {
            alert.messageText = "Saved day is ahead of this Mac"
            alert.informativeText += "\n\nCheck the Mac date first. A corrected copy starts on " + info.Today + " with marks and daily count reset. History, dated notes and plans keep their dates. The original stays unchanged."
            alert.addButton(withTitle: "Cancel")
            alert.addButton(withTitle: forReader ? "Choose folder for corrected copy…" : "Create corrected copy")
            guard alert.runModal() == .alertSecondButtonReturn else { return nil }
        } else {
            alert.addButton(withTitle: forReader ? "Choose folder…" : "Create restored copy")
            alert.addButton(withTitle: "Cancel")
            guard alert.runModal() == .alertFirstButtonReturn else { return nil }
        }
        var destination: URL?
        if forReader {
            let folder = NSOpenPanel()
            folder.canChooseFiles = false
            folder.canChooseDirectories = true
            folder.canCreateDirectories = true
            folder.prompt = "Create reader copy"
            folder.message = "Choose a private destination outside any active desk. A new Reader Copy folder will contain two verified copies of the restored state."
            guard folder.runModal() == .OK, let url = folder.url else { return nil }
            destination = url
        }
        return try restore(file, preview: info, correctDate: future, readerFolder: destination)
    }

    func chooseDesk() throws -> (URL,Bool)? {
        let manager = FileManager.default
        let hasOriginal = manager.fileExists(atPath: original.path)
        let copies = try manager.contentsOfDirectory(at: root, includingPropertiesForKeys: [.isDirectoryKey,.isSymbolicLinkKey])
            .filter { item in
                guard item.lastPathComponent.hasPrefix("Restored "),
                      let details = try? item.resourceValues(forKeys: [.isDirectoryKey,.isSymbolicLinkKey]) else { return false }
                return details.isDirectory == true && details.isSymbolicLink == false
            }.sorted { $0.lastPathComponent > $1.lastPathComponent }
        if hasOriginal && copies.isEmpty && !NSEvent.modifierFlags.contains(.option) {
            return (original,false)
        }
        let alert = NSAlert()
        let picker = NSPopUpButton(frame: NSRect(x: 0,y: 0,width: 320,height: 30))
        if copies.isEmpty && !hasOriginal {
            alert.messageText = "Welcome to Quillperch"
            alert.informativeText = "Plan four priorities, start a focus timer and review your day. Your work stays on this Mac. You can also restore a backup as a separate desk."
            alert.addButton(withTitle: "Start a new desk")
        } else {
            alert.messageText = "Choose a desk"
            alert.informativeText = "Each copy has its own history. Changes stay in that copy."
            picker.addItem(withTitle: hasOriginal ? "Original pilot desk" : "Create a new empty desk")
            for item in copies { picker.addItem(withTitle: item.lastPathComponent) }
            if !hasOriginal && !copies.isEmpty { picker.selectItem(at: 1) }
            alert.accessoryView = picker
            alert.addButton(withTitle: "Open")
        }
        alert.addButton(withTitle: "Restore a copy…")
        alert.addButton(withTitle: "Cancel")
        switch alert.runModal() {
        case .alertFirstButtonReturn:
            let index = picker.indexOfSelectedItem
            if index > 0 { return (copies[index-1],false) }
            return (original,!hasOriginal)
        case .alertSecondButtonReturn:
            guard let target = try chooseRestore() else { return nil }
            return (target,false)
        default: return nil
        }
    }
}

extension Pilot {
    func transferNotice(_ title: String, _ detail: String) {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = detail
        alert.runModal()
    }

    private func showReaderCopy(_ copy: URL, empty: Bool) {
        let alert = NSAlert()
        alert.messageText = empty ? "Empty reader copy verified" : "Reader copy verified"
        alert.informativeText = copy.lastPathComponent + "\n\nThe new folder contains two checked copies. Nothing was installed or activated. Keep any earlier desk and backup. Eject USB drives safely."
        alert.addButton(withTitle: "Done")
        alert.addButton(withTitle: "Show in Finder")
        if alert.runModal() == .alertSecondButtonReturn {
            NSWorkspace.shared.activateFileViewerSelecting([copy])
        }
    }

    @objc func createEmptyReaderCopy() {
        let picker = NSOpenPanel()
        picker.title = "Prepare a new reader desk"
        picker.message = "Create a separate folder with four blank priorities, a 25-minute timer and the Pixel cat. No Mac records are copied. To keep earlier work, cancel and use Create Reader Copy from Backup."
        picker.canChooseDirectories = true
        picker.canChooseFiles = false
        picker.canCreateDirectories = true
        picker.prompt = "Create Empty Copy"
        guard picker.runModal() == .OK, let folder = picker.url else { return }
        do {
            showReaderCopy(try recovery.emptyReaderCopy(in: folder), empty: true)
        } catch {
            transferNotice("Empty copy not verified", "Keep any existing desk. Choose a writable folder on this Mac outside a desk folder and try again. Leave incomplete copies unused.")
        }
    }

    @objc func createReaderCopy() {
        do {
            guard let copy = try recovery.chooseRestore(forReader: true) else { return }
            showReaderCopy(copy, empty: false)
        } catch {
            transferNotice("Reader copy not verified", "Keep the original backup. Check the file and choose a writable folder outside an existing desk. Do not use a partial copy.")
        }
    }

    @objc func backupReader() { exportFolder(damaged: false) }
    @objc func recoverFolder() { exportFolder(damaged: true) }

    private func exportFolder(damaged: Bool) {
        let source = NSOpenPanel()
        source.canChooseDirectories = true
        source.canChooseFiles = false
        source.prompt = "Select desk folder"
        source.message = damaged
            ? "Choose a private copy of a damaged folder containing state.A and state.B. A surviving version may lack recent changes."
            : "Exit the reader desk first. Choose its offline folder containing state.A and state.B, or a private copy of that folder."
        source.directoryURL = recovery.root
        guard source.runModal() == .OK, let folder = source.url else { return }
        let destination = NSOpenPanel()
        destination.canChooseDirectories = true
        destination.canChooseFiles = false
        destination.canCreateDirectories = true
        destination.prompt = damaged ? "Export surviving version" : "Back up reader folder"
        destination.message = "Choose a different private folder. The unencrypted export may include notes, events, history, drafts and pictures. The source folder stays unchanged."
        guard destination.runModal() == .OK, let target = destination.url else { return }
        do {
            let file = try damaged ? recovery.salvage(folder, to: target) : recovery.export(folder, to: target)
            let check = try recovery.preview(file)
            transferNotice(damaged ? "Recovered file verified" : "Reader backup verified", file.lastPathComponent + "\nSaved day " + check.Day + ". " + check.pictures + ". Use Restore as New Desk to review the counts before opening a copy. Keep both original files.")
        } catch {
            transferNotice("Could not verify a backup", damaged
                ? "Keep both original files. Choose a damaged desk with one readable copy and an output folder outside it. For a healthy desk, use Back Up Reader Folder."
                : "Keep the original files. Choose a healthy offline desk and a different writable destination. For a damaged copy, use Recover Desk Folder.")
        }
    }

    @objc func checkBackup() { recovery.chooseCheck() }

    @objc func saveBackup() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.prompt = "Save private backup"
        panel.message = "Choose a private folder. The unencrypted file includes notes, drafts, events, history and the pictures you added. Keep a copy on a separate drive."
        guard panel.runModal() == .OK, let folder = panel.url else { return }
        web.evaluateJavaScript("window.readerDesk && window.readerDesk.readyForBackup()") { [weak self] status, _ in
            guard let self = self else { return }
            guard status as? Bool == true else {
                self.transferNotice("Backup not started", "Wait for Saved here or retry the pending edit.")
                return
            }
            do {
                let file = try self.recovery.export(self.desk, to: folder)
                let check = try self.recovery.preview(file)
                self.transferNotice("Backup verified", file.lastPathComponent + " was saved in the selected folder. Keep this file private.\n\n" + check.pictures)
            } catch {
                self.transferNotice("Backup not verified", "Keep your original desk. Check the folder and free space before retrying.")
            }
        }
    }

    @objc func restoreBackup() {
        do {
            guard let copy = try recovery.chooseRestore() else { return }
            transferNotice("Separate copy created", "Your current window is unchanged. Reopen the app and select " + copy.lastPathComponent + ".")
        } catch {
            transferNotice("Restore not confirmed", "Keep the original files. Check the selected file and available space. A changed or unsupported file cannot be restored.")
        }
    }
}
