import SwiftUI

enum Picture: String, CaseIterable, Identifiable {
    case saver, balanced, sharp
    var id: String { rawValue }
    var name: String { ["saver": "Data saver", "balanced": "Balanced", "sharp": "Sharp"][rawValue]! }
    var detail: String {
        ["saver": "720p, 30 pictures a second. Up to 1.1 GB an hour.",
         "balanced": "1080p, 60 pictures a second. Up to 3.6 GB an hour.",
         "sharp": "Your screen's full size. Best on Wi-Fi."][rawValue]!
    }
    var ask: (height: Int, fps: Int, kbps: Int) {
        switch self {
        case .saver: return (720, 30, 2500)
        case .balanced: return (1080, 60, 8000)
        case .sharp: return (0, 60, 25000)
        }
    }
}

enum TouchMode: String, CaseIterable, Identifiable {
    case touch, pad, game
    var id: String { rawValue }
    var name: String { ["touch": "Touch", "pad": "Trackpad", "game": "Game"][rawValue]! }
    var icon: String { ["touch": "hand.tap", "pad": "cursorarrow", "game": "gamecontroller"][rawValue]! }
}

struct Screen: Identifiable, Equatable {
    let id: Int
    let name: String
}

/// A live view of the PC. It connects, reconnects, and sends what you do.
@MainActor
final class Session: ObservableObject {
    enum Phase: Equatable { case connecting, live, lost(String), ended(String) }

    @Published var phase: Phase = .connecting
    @Published var note: String?
    @Published var delay: Int?
    @Published var screens: [Screen] = []
    @Published var screen = 0 { didSet { if screen != oldValue { begin() } } }
    @Published var videoSize = CGSize(width: 1920, height: 1080)
    @Published var armed: Set<String> = [] // Ctrl, Shift and so on, waiting for the next key
    @Published var picture: Picture {
        didSet {
            UserDefaults.standard.set(picture.rawValue, forKey: "picture")
            if picture != oldValue { begin() }
        }
    }

    let pc: PC
    let player = VideoPlayer()
    private var wire: Wire?
    private var job: Task<Void, Never>?

    init(pc: PC) {
        self.pc = pc
        picture = Picture(rawValue: UserDefaults.standard.string(forKey: "picture") ?? "") ?? .balanced
    }

    func start() {
        guard job == nil else { return }
        phase = .connecting
        job = Task { [weak self] in
            var tries = 0
            while !Task.isCancelled {
                guard let self else { return }
                do {
                    try await self.run()
                    tries = 0
                } catch let e as NotPaired {
                    if !Task.isCancelled { self.phase = .ended(e.message) }
                    return
                } catch {
                    if Task.isCancelled { return }
                    if case .ended = self.phase { return }
                    if self.phase == .live { tries = 0 }
                    tries += 1
                    self.phase = .lost(error.localizedDescription)
                }
                self.delay = nil
                self.armed = []
                try? await Task.sleep(for: .seconds(min(Double(tries), 5)))
            }
        }
    }

    func stop() {
        job?.cancel()
        job = nil
        wire?.close()
        wire = nil
    }

    private func run() async throws {
        let (w, ready) = try await pc.connect(as: "screen")
        if Task.isCancelled { w.close(); return }
        wire = w
        defer { w.close(); if wire === w { wire = nil } }
        screens = (ready["monitors"] as? [Message] ?? []).compactMap {
            guard let i = $0["index"] as? Int else { return nil }
            return Screen(id: i, name: $0["name"] as? String ?? "Screen \(i + 1)")
        }
        if !screens.contains(where: { $0.id == screen }) { screen = screens.first?.id ?? 0 }
        begin()
        let pings = Task { [weak w] in
            while !Task.isCancelled, let w {
                w.send(["t": "ping", "ts": ProcessInfo.processInfo.systemUptime])
                try? await Task.sleep(for: .seconds(2))
            }
        }
        defer { pings.cancel() }
        let player = self.player
        // Reading happens away from the main thread so a busy screen never
        // holds up the picture.
        try await Task.detached(priority: .userInitiated) { [weak self] in
            var fresh = true
            while true {
                let (kind, body) = try await w.read()
                switch kind {
                case Wire.Kind.config:
                    player.setUp(body)
                case Wire.Kind.frame where body.count > 5:
                    let n = body.u32(at: 0)
                    let ok = player.show(body.subdata(in: body.startIndex + 5..<body.endIndex), key: body[body.startIndex + 4] == 1)
                    w.send(["t": "ack", "n": n])
                    if fresh || !ok {
                        fresh = false
                        await self?.arrived(ok)
                    }
                case Wire.Kind.json:
                    if let m = try? JSONSerialization.jsonObject(with: body) as? Message { await self?.heard(m) }
                default:
                    break
                }
            }
        }.value
    }

    private func arrived(_ ok: Bool) {
        if ok { phase = .live; note = nil } else { begin() }
    }

    private func heard(_ m: Message) {
        switch m["t"] as? String {
        case "stream":
            if let w = m["w"] as? Double, let h = m["h"] as? Double, w > 0, h > 0 { videoSize = CGSize(width: w, height: h) }
            note = nil
        case "note":
            note = m["msg"] as? String
        case "pong":
            if let ts = m["ts"] as? Double { delay = max(1, Int((ProcessInfo.processInfo.systemUptime - ts) * 1000)) }
        case "bye":
            phase = .ended(m["why"] as? String ?? "Your PC ended the connection")
        default:
            break
        }
    }

    private func begin() {
        let a = picture.ask
        wire?.send(["t": "start", "monitor": screen, "height": a.height, "fps": a.fps, "kbps": a.kbps])
    }

    // MARK: what you do

    func move(_ p: CGPoint) { wire?.send(["t": "move", "x": Double(p.x), "y": Double(p.y)]) }
    func nudge(_ x: Int, _ y: Int) { if x != 0 || y != 0 { wire?.send(["t": "rel", "x": x, "y": y]) } }
    func wheel(_ x: Int, _ y: Int) { if x != 0 || y != 0 { wire?.send(["t": "wheel", "x": x, "y": y]) } }
    func button(_ b: String, _ down: Bool) { wire?.send(["t": "btn", "b": b, "down": down]) }
    func key(_ k: String, _ down: Bool) { wire?.send(["t": "key", "k": k, "down": down]) }

    func click(_ b: String = "left") {
        let mods = takeArmed()
        mods.forEach { key($0, true) }
        button(b, true)
        button(b, false)
        mods.reversed().forEach { key($0, false) }
    }

    /// Presses keys together, like Ctrl and S.
    func press(_ keys: String...) {
        let all = takeArmed().filter { !keys.contains($0) } + keys
        all.forEach { key($0, true) }
        all.reversed().forEach { key($0, false) }
    }

    func type(_ s: String) {
        if !armed.isEmpty, let k = Keys.code(for: s) {
            press(k)
        } else if s == "\n" {
            press("Enter")
        } else {
            wire?.send(["t": "text", "s": s])
        }
    }

    func arm(_ k: String) { if armed.contains(k) { armed.remove(k) } else { armed.insert(k) } }

    private func takeArmed() -> [String] {
        let order = ["ControlLeft", "AltLeft", "ShiftLeft", "MetaLeft"].filter(armed.contains)
        if !armed.isEmpty { armed = [] }
        return order
    }
}

enum Keys {
    private static let marks: [String: String] = [
        " ": "Space", "\n": "Enter", "-": "Minus", "=": "Equal", "[": "BracketLeft", "]": "BracketRight", "\\": "Backslash",
        ";": "Semicolon", "'": "Quote", "`": "Backquote", ",": "Comma", ".": "Period", "/": "Slash",
    ]

    static func code(for s: String) -> String? {
        let u = s.uppercased()
        if u.count == 1, let c = u.unicodeScalars.first {
            if ("A"..."Z").contains(c) { return "Key\(u)" }
            if ("0"..."9").contains(c) { return "Digit\(u)" }
        }
        return marks[s]
    }
}
