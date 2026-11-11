import Foundation

public struct JSError: Error, Equatable, LocalizedError {
    public var message: String
    public init(_ message: String) { self.message = message }
    public var errorDescription: String? { message }
}

/// Runs the `js` CLI. The app does all its server work through it.
public final class JSRunner: Sendable {
    public let binary: URL
    private let environment: [String: String]

    public init(binary: URL, environment: [String: String] = [:]) {
        self.binary = binary
        self.environment = environment
    }

    /// Finds `js`: next to the app's executable, then `$JS_BIN`, then the usual install directories.
    public static func locate(bundle: Bundle = .main) -> URL? {
        var candidates: [URL] = []
        if let exe = bundle.executableURL {
            candidates.append(exe.deletingLastPathComponent().appendingPathComponent("js"))
        }
        let env = ProcessInfo.processInfo.environment
        if let p = env["JS_BIN"], !p.isEmpty {
            candidates.append(URL(fileURLWithPath: p))
        }
        var dirs = ["/usr/local/bin", "/opt/homebrew/bin"]
        dirs.append(contentsOf: (env["PATH"] ?? "").split(separator: ":").map(String.init))
        for d in dirs {
            candidates.append(URL(fileURLWithPath: d).appendingPathComponent("js"))
        }
        return candidates.first { FileManager.default.isExecutableFile(atPath: $0.path) }
    }

    /// Shares one file. Events arrive as `js` prints them. Returns the share URL.
    public func put(path: String, title: String?,
                    onEvent: @escaping @Sendable (ProgressEvent) -> Void) async throws -> String {
        var args = ["put", path, "--progress=ndjson", "--no-copy"]
        if let title, !title.isEmpty {
            args += ["--title", title]
        }
        let state = PutState()
        let result = try await execute(args) { line in
            guard let ev = decodeProgress(line) else { return }
            state.record(ev)
            onEvent(ev)
        }
        if let message = state.errorMessage {
            throw JSError(message)
        }
        if result.status != 0 {
            throw JSError(Self.lastLine(result.stderr) ?? "js exited with status \(result.status)")
        }
        guard let url = state.url else {
            throw JSError("js finished without reporting a URL")
        }
        return url
    }

    public func list(limit: Int = 20) async throws -> [RemoteShare] {
        let out = try await run(["ls", "--json", "--limit", String(limit)]).stdout
        guard let data = out.data(using: .utf8) else { return [] }
        if out.trimmingCharacters(in: .whitespacesAndNewlines) == "null" { return [] }
        do {
            return try JSONDecoder().decode([RemoteShare].self, from: data)
        } catch {
            throw JSError("could not read the share list from js")
        }
    }

    public func expire(_ slug: String) async throws {
        _ = try await run(["expire", slug])
    }

    public func remove(_ slug: String) async throws {
        _ = try await run(["rm", slug])
    }

    public func setToken(_ token: String, server: String) async throws {
        _ = try await run(["token", "set", token, "--server", server])
    }

    /// Runs `js` with args. A non-zero exit throws, with the last line of stderr as the message.
    @discardableResult
    public func run(_ args: [String]) async throws -> (stdout: String, stderr: String) {
        let collected = Lines()
        let result = try await execute(args) { collected.add($0) }
        if result.status != 0 {
            throw JSError(Self.lastLine(result.stderr) ?? "js exited with status \(result.status)")
        }
        return (collected.joined, result.stderr)
    }

    // MARK: - Process plumbing

    private struct Exit {
        var status: Int32
        var stderr: String
    }

    private func execute(_ args: [String], onLine: @escaping @Sendable (String) -> Void) async throws -> Exit {
        guard FileManager.default.isExecutableFile(atPath: binary.path) else {
            throw JSError("js not found at \(binary.path)")
        }
        let binary = self.binary
        let environment = self.environment
        return try await withCheckedThrowingContinuation { cont in
            DispatchQueue.global(qos: .userInitiated).async {
                let proc = Process()
                proc.executableURL = binary
                proc.arguments = args
                var env = ProcessInfo.processInfo.environment
                for (k, v) in environment { env[k] = v }
                proc.environment = env
                let outPipe = Pipe(), errPipe = Pipe()
                proc.standardOutput = outPipe
                proc.standardError = errPipe
                proc.standardInput = FileHandle.nullDevice
                do {
                    try proc.run()
                } catch {
                    cont.resume(throwing: JSError("could not start js: \(error.localizedDescription)"))
                    return
                }
                // stderr is drained on its own queue so a chatty process can't block on a full pipe.
                let errBox = Lines()
                let errDone = DispatchSemaphore(value: 0)
                DispatchQueue.global(qos: .utility).async {
                    let data = errPipe.fileHandleForReading.readDataToEndOfFile()
                    errBox.add(String(decoding: data, as: UTF8.self))
                    errDone.signal()
                }
                var buffer = LineBuffer()
                let handle = outPipe.fileHandleForReading
                while true {
                    let chunk = handle.availableData
                    if chunk.isEmpty { break }
                    for line in buffer.append(chunk) { onLine(line) }
                }
                for line in buffer.flush() { onLine(line) }
                proc.waitUntilExit()
                errDone.wait()
                cont.resume(returning: Exit(status: proc.terminationStatus, stderr: errBox.joined))
            }
        }
    }

    private static func lastLine(_ s: String) -> String? {
        let line = s.split(whereSeparator: \.isNewline).last.map(String.init)?
            .trimmingCharacters(in: .whitespaces)
        guard var line, !line.isEmpty else { return nil }
        if line.hasPrefix("Error: ") { line.removeFirst("Error: ".count) }
        return line
    }
}

private final class PutState: @unchecked Sendable {
    private let lock = NSLock()
    private var _url: String?
    private var _error: String?

    func record(_ ev: ProgressEvent) {
        lock.lock()
        defer { lock.unlock() }
        if let u = ev.url, ev.phase == "created" || ev.phase == "done" { _url = u }
        if ev.phase == "error" { _error = ev.error ?? "upload failed" }
    }
    var url: String? { lock.lock(); defer { lock.unlock() }; return _url }
    var errorMessage: String? { lock.lock(); defer { lock.unlock() }; return _error }
}

private final class Lines: @unchecked Sendable {
    private let lock = NSLock()
    private var lines: [String] = []
    func add(_ s: String) { lock.lock(); lines.append(s); lock.unlock() }
    var joined: String { lock.lock(); defer { lock.unlock() }; return lines.joined(separator: "\n") }
}
