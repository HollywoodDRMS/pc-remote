import CryptoKit
import Foundation
import Network
import Security

struct Trouble: LocalizedError {
    let message: String
    init(_ message: String) { self.message = message }
    var errorDescription: String? { message }
}

extension Data {
    var hex: String { map { String(format: "%02x", $0) }.joined() }

    init?(hex: String) {
        guard hex.count % 2 == 0 else { return nil }
        var out = Data()
        var i = hex.startIndex
        while i < hex.endIndex {
            let j = hex.index(i, offsetBy: 2)
            guard let b = UInt8(hex[i..<j], radix: 16) else { return nil }
            out.append(b)
            i = j
        }
        self = out
    }

    func u32(at offset: Int) -> UInt32 {
        var v: UInt32 = 0
        for k in 0..<4 { v = v << 8 | UInt32(self[startIndex + offset + k]) }
        return v
    }
}

typealias Message = [String: Any]

/// One encrypted connection to the PC. Every message is 1 byte for its kind,
/// 4 bytes for its length, then the message itself.
final class Wire: @unchecked Sendable {
    enum Kind { static let json: UInt8 = 1, config: UInt8 = 2, frame: UInt8 = 3, chunk: UInt8 = 4 }

    private final class Seen: @unchecked Sendable { var fingerprint = ""; var wrong = false }

    private static let queue = DispatchQueue(label: "pcremote.wire", qos: .userInteractive)
    private let conn: NWConnection
    private let seen: Seen

    /// The PC's identity, known once the connection is open.
    var fingerprint: String { seen.fingerprint }

    /// `expecting` is the identity from the QR code. Anything else is refused.
    init(host: String, port: UInt16, expecting: String?) {
        let seen = Seen()
        self.seen = seen
        let tls = NWProtocolTLS.Options()
        let sec = tls.securityProtocolOptions
        sec_protocol_options_set_min_tls_protocol_version(sec, .TLSv13)
        sec_protocol_options_set_tls_server_name(sec, "pcremote")
        sec_protocol_options_set_verify_block(sec, { _, trust, done in
            let ref = sec_trust_copy_ref(trust).takeRetainedValue()
            guard let chain = SecTrustCopyCertificateChain(ref) as? [SecCertificate], let cert = chain.first else {
                done(false)
                return
            }
            let sum = Data(SHA256.hash(data: SecCertificateCopyData(cert) as Data)).hex
            seen.fingerprint = sum
            seen.wrong = expecting != nil && expecting != sum
            done(!seen.wrong)
        }, Self.queue)
        let tcp = NWProtocolTCP.Options()
        tcp.noDelay = true
        tcp.connectionTimeout = 15
        conn = NWConnection(host: NWEndpoint.Host(host), port: NWEndpoint.Port(rawValue: port) ?? 47800, using: NWParameters(tls: tls, tcp: tcp))
    }

    deinit { conn.cancel() }

    func open() async throws {
        let seen = self.seen
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
                var done = false // only touched on the queue
                let finish: (Error?) -> Void = { error in
                    if done { return }
                    done = true
                    if let error { c.resume(throwing: error) } else { c.resume() }
                }
                conn.stateUpdateHandler = { state in
                    switch state {
                    case .ready:
                        finish(nil)
                    case .failed, .waiting:
                        finish(Trouble(seen.wrong ? "This isn't the PC you paired with, so PC Remote didn't connect." : "Can't reach your PC"))
                    case .cancelled:
                        finish(Trouble("Can't reach your PC"))
                    default:
                        break
                    }
                }
                conn.start(queue: Self.queue)
                Self.queue.asyncAfter(deadline: .now() + 20) { [conn] in
                    if !done { finish(Trouble("Your PC didn't answer")); conn.cancel() }
                }
            }
        } onCancel: { [conn] in conn.cancel() }
    }

    func close() { conn.cancel() }

    private static func pack(_ kind: UInt8, _ body: Data) -> Data {
        var out = Data(capacity: 5 + body.count)
        out.append(kind)
        withUnsafeBytes(of: UInt32(body.count).bigEndian) { out.append(contentsOf: $0) }
        out.append(body)
        return out
    }

    /// Sends without waiting, for taps and keys.
    func send(_ m: Message) {
        guard let b = try? JSONSerialization.data(withJSONObject: m) else { return }
        conn.send(content: Self.pack(Kind.json, b), completion: .idempotent)
    }

    /// Sends and waits until it's on its way, for files.
    func push(_ kind: UInt8, _ body: Data) async throws {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            conn.send(content: Self.pack(kind, body), completion: .contentProcessed { e in
                if e != nil { c.resume(throwing: Trouble("The connection dropped")) } else { c.resume() }
            })
        }
    }

    func read() async throws -> (kind: UInt8, body: Data) {
        let head = try await bytes(5)
        let n = Int(head.u32(at: 1))
        guard n <= 64 << 20 else { throw Trouble("Your PC sent something unexpected") }
        return (head[head.startIndex], n == 0 ? Data() : try await bytes(n))
    }

    func readMessage() async throws -> Message {
        let (kind, body) = try await read()
        guard kind == Kind.json, let m = try JSONSerialization.jsonObject(with: body) as? Message else {
            throw Trouble("Your PC sent something unexpected")
        }
        return m
    }

    private func bytes(_ n: Int) async throws -> Data {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Data, Error>) in
            conn.receive(minimumIncompleteLength: n, maximumLength: n) { data, _, _, _ in
                if let data, data.count == n { c.resume(returning: data) } else { c.resume(throwing: Trouble("The connection dropped")) }
            }
        }
    }
}

/// A PC this phone is paired with.
struct PC: Codable, Equatable {
    var name: String
    var host: String
    var port: UInt16
    var fingerprint: String
    var id: String
    var secret: String

    /// Connects and proves who we are. The secret itself is never sent.
    func connect(as role: String) async throws -> (wire: Wire, ready: Message) {
        let at = try await Link.route(host: host, port: port)
        let wire = Wire(host: at.host, port: at.port, expecting: fingerprint)
        try await wire.open()
        let hello = try await wire.readMessage()
        guard let nonce = hello["nonce"] as? String, let key = Data(hex: secret) else { throw Trouble("Your PC sent something unexpected") }
        let proof = HMAC<SHA256>.authenticationCode(for: Data("pcremote-auth|\(nonce)|\(wire.fingerprint)".utf8), using: SymmetricKey(data: key))
        wire.send(["t": "auth", "id": id, "mac": Data(proof).hex, "role": role])
        let answer = try await wire.readMessage()
        guard answer["t"] as? String == "ready" else {
            throw NotPaired(message: answer["why"] as? String ?? "Your PC said no")
        }
        return (wire, answer)
    }

    static func pair(host: String, port: UInt16, fingerprint: String?, code: String, device: String) async throws -> PC {
        let at = try await Link.route(host: host, port: port)
        let wire = Wire(host: at.host, port: at.port, expecting: fingerprint)
        defer { wire.close() }
        try await wire.open()
        _ = try await wire.readMessage()
        wire.send(["t": "pair", "code": code, "device": device])
        let a = try await wire.readMessage()
        guard a["t"] as? String == "paired", let id = a["id"] as? String, let secret = a["secret"] as? String else {
            throw Trouble(a["why"] as? String ?? "Your PC said no")
        }
        return PC(name: a["name"] as? String ?? "PC", host: host, port: port, fingerprint: wire.fingerprint, id: id, secret: secret)
    }
}

struct NotPaired: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

/// Keeps the pairing in the iPhone's keychain.
enum Saved {
    private static let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: "pcremote",
        kSecAttrAccount as String: "pc",
    ]

    static func load() -> PC? {
        var q = query
        q[kSecReturnData as String] = true
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return try? JSONDecoder().decode(PC.self, from: d)
    }

    @discardableResult
    static func store(_ pc: PC?) -> Bool {
        SecItemDelete(query as CFDictionary)
        guard let pc, let d = try? JSONEncoder().encode(pc) else { return true }
        var q = query
        q[kSecValueData as String] = d
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        return SecItemAdd(q as CFDictionary, nil) == errSecSuccess
    }
}
