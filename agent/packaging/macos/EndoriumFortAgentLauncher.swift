import AppKit
import Foundation

private enum LauncherLog {
    static let directory: URL? = {
        guard let home = FileManager.default.homeDirectoryForCurrentUser as URL? else { return nil }
        return home.appendingPathComponent("Library/Logs/EndoriumFortAgent", isDirectory: true)
    }()

    static let fileURL: URL? = directory?.appendingPathComponent("launcher.log")

    // Deep links carry the API token: never write it (nor a ticket or code).
    static func redact(_ text: String) -> String {
        guard let regex = try? NSRegularExpression(
            pattern: "((?:token|ticket|code|password|secret|credential)=)[^&\\s\"]*",
            options: [.caseInsensitive])
        else { return "[masqué]" }
        let range = NSRange(text.startIndex..., in: text)
        return regex.stringByReplacingMatches(in: text, range: range, withTemplate: "$1***")
    }

    static func write(_ message: String) {
        guard let directory, let fileURL else { return }
        do {
            // Only this user reads the log (also for files from older versions).
            try FileManager.default.createDirectory(
                at: directory, withIntermediateDirectories: true,
                attributes: [.posixPermissions: 0o700])
            try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: directory.path)
            if !FileManager.default.fileExists(atPath: fileURL.path) {
                FileManager.default.createFile(
                    atPath: fileURL.path, contents: nil, attributes: [.posixPermissions: 0o600])
            }
            try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: fileURL.path)
            let timestamp = ISO8601DateFormatter().string(from: Date())
            let line = "[\(timestamp)] \(redact(message))\n"
            let data = Data(line.utf8)
            let handle = try FileHandle(forWritingTo: fileURL)
            defer { try? handle.close() }
            try handle.seekToEnd()
            try handle.write(contentsOf: data)
        } catch {
            fputs("EndoriumFort launcher logging failed: \(error)\n", stderr)
        }
    }
}

// The launcher is an invisible (.accessory) URL-scheme router. It runs the CLI
// agent inside Terminal.app so its output stays visible, then quits.
final class AppDelegate: NSObject, NSApplicationDelegate {
    // What a console writes its links with. The login shell reads the link first,
    // and none of these characters is special between quotes, in any shell.
    private static let linkCharacters = CharacterSet(
        charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~*:/?&=%+")

    private let agentBinaryPath: String
    private var handledOpenEvent = false

    init(agentBinaryPath: String) {
        self.agentBinaryPath = agentBinaryPath
        LauncherLog.write("launcher.init agent=\(agentBinaryPath)")
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)
        LauncherLog.write("launcher.didFinishLaunching args=\(CommandLine.arguments)")

        let launchArgs = CommandLine.arguments.dropFirst()
        if let deepLink = launchArgs.first(where: isDeepLink) {
            handledOpenEvent = true
            LauncherLog.write("launcher.deepLink.fromArgs url=\(deepLink)")
            runInTerminal(args: [deepLink])
            terminateSoon()
            return
        }

        DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { [self] in
            if handledOpenEvent {
                return
            }
            LauncherLog.write("launcher.manualOpen.interactive")
            runInTerminal(args: [])
            terminateSoon()
        }
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        let deepLinks = urls.map(\.absoluteString).filter(isDeepLink)
        LauncherLog.write("launcher.openURLs count=\(urls.count) deepLinks=\(deepLinks.count)")
        guard !deepLinks.isEmpty else { return }

        handledOpenEvent = true
        for deepLink in deepLinks {
            LauncherLog.write("launcher.deepLink.fromOpenURLs url=\(deepLink)")
            runInTerminal(args: [deepLink])
        }
        terminateSoon()
    }

    // Run the CLI inside Terminal.app. With no args it starts interactive mode; a
    // deep link is passed through so the CLI runs it (tunnel logs stay visible).
    private func runInTerminal(args: [String]) {
        guard FileManager.default.isExecutableFile(atPath: agentBinaryPath) else {
            LauncherLog.write("launcher.agentBinary.missing path=\(agentBinaryPath)")
            showError(
                message: "Binaire agent introuvable",
                info: agentBinaryPath
            )
            return
        }
        guard args.allSatisfy({ $0.unicodeScalars.allSatisfy(Self.linkCharacters.contains) }) else {
            LauncherLog.write("launcher.deepLink.refused")
            showError(
                message: "Lien refusé",
                info: "Il contient un caractère que les liens de la console n'ont pas."
            )
            return
        }

        var command = shellQuote(agentBinaryPath)
        if args.isEmpty {
            command = "clear; " + command
        } else {
            command += " " + args.map(shellQuote).joined(separator: " ")
        }

        // A deep link (args present) is a transient session: close its window once
        // the agent exits (connection lost). Interactive mode (no args) stays open.
        let script: String
        if args.isEmpty {
            script = """
            tell application "Terminal"
                activate
                do script "\(appleScriptEscape(command))"
            end tell
            """
        } else {
            script = """
            tell application "Terminal"
                activate
                set theTab to do script "\(appleScriptEscape(command))"
                repeat while busy of theTab
                    delay 0.5
                end repeat
                try
                    close (first window whose tabs contains theTab)
                end try
            end tell
            """
        }
        let task = Process()
        task.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
        task.arguments = ["-e", script]
        do {
            try task.run()
            LauncherLog.write("launcher.terminal.started pid=\(task.processIdentifier)")
        } catch {
            LauncherLog.write("launcher.terminal.failed error=\(error.localizedDescription)")
            showError(
                message: "Impossible d'ouvrir le terminal",
                info: error.localizedDescription
            )
        }
    }

    private func terminateSoon() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
            LauncherLog.write("launcher.terminate")
            NSApp.terminate(nil)
        }
    }

    // Single-quote a value for a POSIX shell so spaces and URL characters survive.
    private func shellQuote(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    // Escape a string so it can be embedded inside an AppleScript double-quoted literal.
    private func appleScriptEscape(_ value: String) -> String {
        value
            .replacingOccurrences(of: "\\", with: "\\\\")
            .replacingOccurrences(of: "\"", with: "\\\"")
    }

    private func showError(message: String, info: String) {
        LauncherLog.write("launcher.showError message=\(message) info=\(info)")
        let alert = NSAlert()
        alert.alertStyle = .critical
        alert.messageText = message
        alert.informativeText = info
        alert.addButton(withTitle: "OK")
        NSApp.activate(ignoringOtherApps: true)
        alert.runModal()
    }
}

private func isDeepLink(_ value: String) -> Bool {
    value.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().hasPrefix("endoriumfort://")
}

let agentBinaryPath = Bundle.main.path(forAuxiliaryExecutable: "endoriumfort-agent-bin") ?? ""
let app = NSApplication.shared
let delegate = AppDelegate(agentBinaryPath: agentBinaryPath)
app.delegate = delegate
app.run()
