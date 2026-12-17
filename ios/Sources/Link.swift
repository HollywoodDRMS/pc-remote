import Combine
import Foundation
import UIKit

/// The private tunnel built into this app. It runs Tailscale's own code, so the
/// Tailscale app isn't needed.
@MainActor
final class Link: ObservableObject {
    static let shared = Link()

    struct State: Codable, Equatable {
        var phase = "starting"
        var signIn = ""
        var ip = ""
        var account = ""
        var problem = ""
    }

    @Published private(set) var state = State()

    nonisolated static let demo: Bool = {
        #if DEBUG
        return ProcessInfo.processInfo.environment["PCREMOTE_DEMO"] != nil
        #else
        return false
        #endif
    }()

    private nonisolated static let queue = DispatchQueue(label: "pcremote.link")
    private var started = false

    func start() {
        guard !started else { return }
        started = true
        if Self.demo {
            state = State(phase: ProcessInfo.processInfo.environment["PCREMOTE_DEMO"] ?? "on", signIn: "https://example.com", ip: "100.64.0.2", account: "you@github")
            return
        }
        Self.queue.async {
            var dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("tunnel")
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            var v = URLResourceValues()
            v.isExcludedFromBackup = true
            try? dir.setResourceValues(v)
            dir.path.withCString { d in
                "pc-remote-iphone".withCString { n in LinkStart(UnsafeMutablePointer(mutating: d), UnsafeMutablePointer(mutating: n)) }
            }
        }
        Task { [weak self] in
            while let self {
                let now = await Self.read()
                if now != self.state { self.state = now }
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    private nonisolated static func read() async -> State {
        await withCheckedContinuation { c in
            DispatchQueue.global().async {
                var s = State()
                if let p = LinkStatus() {
                    if let got = try? JSONDecoder().decode(State.self, from: Data(String(cString: p).utf8)) { s = got }
                    free(p)
                }
                c.resume(returning: s)
            }
        }
    }

    /// Call when the app comes back to the front.
    func wake() {
        guard !Self.demo else { return }
        DispatchQueue.global().async { LinkWake() }
    }

    func signOut() {
        guard !Self.demo else { return }
        DispatchQueue.global().async { LinkSignOut() }
    }

    /// Where to connect so that it comes out at the PC.
    nonisolated static func route(host: String, port: UInt16) async throws -> (host: String, port: UInt16) {
        if demo { return (host, port) }
        let p: Int32 = await withCheckedContinuation { c in
            DispatchQueue.global().async {
                c.resume(returning: host.withCString { LinkDoor(UnsafeMutablePointer(mutating: $0), Int32(port)) })
            }
        }
        guard p > 0, let local = UInt16(exactly: p) else { throw Trouble("The private link isn't ready yet") }
        return ("127.0.0.1", local)
    }
}
