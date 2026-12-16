import AVFoundation
import SafariServices
import SwiftUI

struct Browser: UIViewControllerRepresentable {
    let url: URL
    func makeUIViewController(context: Context) -> SFSafariViewController { SFSafariViewController(url: url) }
    func updateUIViewController(_ c: SFSafariViewController, context: Context) {}
}

/// What the QR code on the PC says.
struct PairCode {
    let host: String, port: UInt16, fingerprint: String, code: String

    init?(_ s: String) {
        guard let u = URLComponents(string: s), u.scheme == "pcremote", u.host == "pair" else { return nil }
        let q = Dictionary((u.queryItems ?? []).map { ($0.name, $0.value ?? "") }, uniquingKeysWith: { a, _ in a })
        guard let h = q["h"], !h.isEmpty, let p = UInt16(q["p"] ?? ""), let f = q["f"], f.count == 64, let c = q["c"], !c.isEmpty else { return nil }
        host = h
        port = p
        fingerprint = f
        code = c
    }
}

/// First run: sign in, then scan the code on the PC.
struct SetupView: View {
    @ObservedObject var link: Link
    let paired: (PC) -> Void
    @State private var signingIn = false
    @State private var scanning = false
    @State private var typing = false
    @State private var busy = false
    @State private var problem: String?

    private var signedIn: Bool { link.state.phase == "on" }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Use your PC from here").font(.largeTitle.bold())
                    Text("Open PC Remote on your PC first, then do these two steps.").foregroundStyle(Theme.soft)
                }
                step(1, "Sign in", done: signedIn) {
                    if signedIn {
                        Text(link.state.account.isEmpty ? "Signed in" : link.state.account).foregroundStyle(Theme.soft)
                    } else if link.state.phase == "approve" {
                        Text("Approve this iPhone on the Tailscale admin page to carry on.").foregroundStyle(Theme.soft)
                    } else {
                        Text("Use the same account as on your PC. It makes a private link between your own devices.").foregroundStyle(Theme.soft)
                        if link.state.phase == "problem" { Text(link.state.problem).foregroundStyle(Theme.bad) }
                        Button(link.state.signIn.isEmpty ? "Getting ready…" : "Sign in") { signingIn = true }
                            .buttonStyle(MainButton())
                            .disabled(link.state.signIn.isEmpty)
                    }
                }
                step(2, "Add your PC", done: false) {
                    Text("On your PC, click Add a phone. Then scan the code it shows.").foregroundStyle(Theme.soft)
                    if signedIn {
                        Button(busy ? "Connecting…" : "Scan code") { problem = nil; scanning = true }.buttonStyle(MainButton()).disabled(busy)
                        Button("Type it instead") { problem = nil; typing = true }.buttonStyle(QuietButton()).disabled(busy)
                    }
                    if let problem { Text(problem).foregroundStyle(Theme.bad).accessibilityIdentifier("problem") }
                }
                .opacity(signedIn ? 1 : 0.5)
            }
            .padding(Theme.gutter)
            .frame(maxWidth: 520)
            .frame(maxWidth: .infinity)
        }
        .background(Theme.bg)
        .sheet(isPresented: $signingIn) {
            if let u = URL(string: link.state.signIn), u.scheme == "https" { Browser(url: u).ignoresSafeArea() }
        }
        .onChange(of: link.state.phase) { _, p in if p == "on" { signingIn = false } }
        .sheet(isPresented: $scanning) {
            ScannerSheet { c in
                scanning = false
                pair(host: c.host, port: c.port, fingerprint: c.fingerprint, code: c.code)
            }
        }
        .sheet(isPresented: $typing) {
            TypeSheet { h, c in
                typing = false
                pair(host: h, port: 47800, fingerprint: nil, code: c)
            }
        }
    }

    private func step<V: View>(_ n: Int, _ title: String, done: Bool, @ViewBuilder _ body: () -> V) -> some View {
        HStack(alignment: .top, spacing: 14) {
            Group {
                if done { Image(systemName: "checkmark").fontWeight(.bold) } else { Text("\(n)").fontWeight(.semibold) }
            }
            .frame(width: 30, height: 30)
            .foregroundStyle(done ? Theme.bg : Theme.text)
            .background(Circle().fill(done ? Theme.live : Theme.line))
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 12) {
                Text(title).font(.title3.weight(.semibold)).padding(.top, 2)
                body()
            }
        }
    }

    private func pair(host: String, port: UInt16, fingerprint: String?, code: String) {
        busy = true
        Task {
            do {
                let pc = try await PC.pair(host: host, port: port, fingerprint: fingerprint, code: code, device: UIDevice.current.name)
                paired(pc)
            } catch {
                problem = error.localizedDescription
            }
            busy = false
        }
    }
}

private struct TypeSheet: View {
    let go: (String, String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var host = ""
    @State private var code = ""

    private var digits: String { code.filter(\.isNumber) }
    private var ready: Bool { host.split(separator: ".").count == 4 && digits.count == 8 }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Address, like 100.101.42.7", text: $host).keyboardType(.decimalPad).accessibilityIdentifier("address")
                    TextField("8-digit code", text: $code).keyboardType(.numberPad).accessibilityIdentifier("code")
                } footer: {
                    Text("Both are next to the QR code on your PC.")
                }
                .listRowBackground(Theme.panel)
            }
            .scrollContentBackground(.hidden)
            .background(Theme.bg)
            .navigationTitle("Type the code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) { Button("Add PC") { go(host, digits) }.disabled(!ready) }
            }
        }
    }
}

private struct ScannerSheet: View {
    let found: (PairCode) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var allowed: Bool?

    var body: some View {
        NavigationStack {
            Group {
                if allowed == true {
                    Scanner(found: found).overlay(alignment: .bottom) {
                        Text("Point at the code on your PC").padding(12)
                            .background(Theme.bg.opacity(0.85), in: RoundedRectangle(cornerRadius: 8)).padding(30)
                    }
                    .ignoresSafeArea(edges: .bottom)
                } else if allowed == false {
                    VStack(spacing: 16) {
                        Text("PC Remote can't use the camera").font(.headline)
                        Text("Turn it on in Settings, or go back and type the code instead.").foregroundStyle(Theme.soft).multilineTextAlignment(.center)
                        Button("Open Settings") {
                            if let u = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(u) }
                        }.buttonStyle(MainButton())
                    }
                    .padding(Theme.gutter)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Theme.bg)
            .navigationTitle("Scan code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        }
        .task { allowed = await AVCaptureDevice.requestAccess(for: .video) }
    }
}

private struct Scanner: UIViewRepresentable {
    let found: (PairCode) -> Void

    final class Eye: UIView, AVCaptureMetadataOutputObjectsDelegate {
        let session = AVCaptureSession()
        var found: (PairCode) -> Void = { _ in }
        private var done = false

        override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }

        func begin() {
            guard let cam = AVCaptureDevice.default(for: .video), let input = try? AVCaptureDeviceInput(device: cam), session.canAddInput(input) else { return }
            session.addInput(input)
            let out = AVCaptureMetadataOutput()
            guard session.canAddOutput(out) else { return }
            session.addOutput(out)
            out.setMetadataObjectsDelegate(self, queue: .main)
            out.metadataObjectTypes = [.qr]
            let l = layer as! AVCaptureVideoPreviewLayer
            l.session = session
            l.videoGravity = .resizeAspectFill
            let s = session
            DispatchQueue.global(qos: .userInitiated).async { s.startRunning() }
        }

        func metadataOutput(_ o: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject], from c: AVCaptureConnection) {
            guard !done, let s = (objects.first as? AVMetadataMachineReadableCodeObject)?.stringValue, let code = PairCode(s) else { return }
            done = true
            UINotificationFeedbackGenerator().notificationOccurred(.success)
            found(code)
        }
    }

    func makeUIView(context: Context) -> Eye {
        let e = Eye()
        e.found = found
        e.begin()
        return e
    }

    func updateUIView(_ v: Eye, context: Context) {}

    static func dismantleUIView(_ v: Eye, coordinator: ()) {
        let s = v.session
        DispatchQueue.global().async { s.stopRunning() }
    }
}
