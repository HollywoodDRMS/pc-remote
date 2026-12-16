import SwiftUI

/// The last look at the PC's screen, so the home screen shows where you left off.
enum LastLook {
    private static var file: URL { FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("last.jpg") }
    static func load() -> UIImage? { UIImage(contentsOfFile: file.path) }
    static func save(_ im: UIImage?) {
        guard let im else { try? FileManager.default.removeItem(at: file); return }
        try? im.jpegData(compressionQuality: 0.8)?.write(to: file, options: .completeFileProtection)
    }
}

struct HomeView: View {
    let pc: PC
    @ObservedObject var link: Link
    let forget: () -> Void
    @Environment(\.scenePhase) private var scene
    @State private var reach: Reach = .checking
    @State private var watching = false
    @State private var files = false
    @State private var settings = false
    @State private var look = LastLook.load()

    private enum Reach: Equatable { case checking, on, off, removed(String) }

    private var status: (Color, String) {
        switch link.state.phase {
        case "on": break
        case "signin": return (Theme.amber, "You're signed out")
        case "problem": return (Theme.bad, "No private link")
        default: return (Theme.amber, "Connecting…")
        }
        switch reach {
        case .checking: return (Theme.amber, "Looking for your PC…")
        case .on: return (Theme.live, "Ready")
        case .off: return (Theme.bad, "Can't reach it. It may be off, asleep or offline.")
        case .removed(let why): return (Theme.bad, why)
        }
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Button { watching = true } label: { picture }.buttonStyle(.plain).disabled(gone).accessibilityLabel("Open \(pc.name)")
                    VStack(alignment: .leading, spacing: 4) {
                        Text(pc.name).font(.title2.bold())
                        HStack(spacing: 8) {
                            Lamp(color: status.0)
                            Text(status.1).foregroundStyle(Theme.soft).accessibilityIdentifier("status")
                        }
                    }
                    .padding(.bottom, 8)
                    if gone {
                        Button("Add it again", action: forget).buttonStyle(MainButton())
                    } else {
                        Button("Control my PC") { watching = true }.buttonStyle(MainButton())
                        Button("Files") { files = true }.buttonStyle(QuietButton())
                    }
                }
                .padding(Theme.gutter)
                .frame(maxWidth: 520)
                .frame(maxWidth: .infinity)
            }
            .background(Theme.bg)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { settings = true } label: { Image(systemName: "gearshape") }.accessibilityLabel("Settings")
                }
            }
        }
        .fullScreenCover(isPresented: $watching) {
            RemoteView(pc: pc) { shot in
                if let shot { look = shot; LastLook.save(shot) }
                watching = false
            }
        }
        .sheet(isPresented: $files) { FilesView(pc: pc) }
        .sheet(isPresented: $settings) { SettingsView(pc: pc, link: link, forget: forget) }
        .task(id: "\(link.state.phase) \(scene == .active) \(watching)") {
            guard link.state.phase == "on", scene == .active, !watching else { return }
            while !Task.isCancelled {
                await check()
                try? await Task.sleep(for: .seconds(reach == .on ? 20 : 5))
            }
        }
    }

    private var gone: Bool { if case .removed = reach { return true } else { return false } }

    private func check() async {
        do {
            let (w, _) = try await pc.connect(as: "check")
            w.close()
            reach = .on
        } catch let e as NotPaired {
            reach = .removed(e.message)
        } catch {
            if !Task.isCancelled { reach = .off }
        }
    }

    private var picture: some View {
        ZStack {
            Color.black
            if let look {
                Image(uiImage: look).resizable().scaledToFit()
            } else {
                Text("Your screen will show here").foregroundStyle(Theme.soft)
            }
        }
        .aspectRatio(16 / 9, contentMode: .fit)
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).stroke(Theme.line, lineWidth: 3))
    }
}

struct SettingsView: View {
    let pc: PC
    @ObservedObject var link: Link
    let forget: () -> Void
    @Environment(\.dismiss) private var dismiss
    @AppStorage("picture") private var picture = Picture.balanced.rawValue
    @AppStorage("padSpeed") private var padSpeed = 1.0
    @AppStorage("lookSpeed") private var lookSpeed = 1.0
    @AppStorage("lookRight") private var lookRight = true
    @State private var askForget = false
    @State private var askOut = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Picture", selection: $picture) {
                        ForEach(Picture.allCases) { Text($0.name).tag($0.rawValue) }
                    }
                } footer: {
                    Text((Picture(rawValue: picture) ?? .balanced).detail + " It lowers itself if your connection is slow.")
                }
                .listRowBackground(Theme.panel)
                Section("Trackpad speed") {
                    Slider(value: $padSpeed, in: 0.4...2.5) { Text("Trackpad speed") }
                }
                .listRowBackground(Theme.panel)
                Section {
                    VStack(alignment: .leading) {
                        Text("Look speed")
                        Slider(value: $lookSpeed, in: 0.3...3) { Text("Look speed") }
                    }
                    Toggle("Hold right-click to look", isOn: $lookRight)
                } header: {
                    Text("Game controls")
                } footer: {
                    Text("Roblox turns the camera with right-click. Turn this off for first-person games.")
                }
                .listRowBackground(Theme.panel)
                Section {
                    Button("Forget \(pc.name)", role: .destructive) { askForget = true }
                    if !link.state.account.isEmpty {
                        Button("Sign out of \(link.state.account)", role: .destructive) { askOut = true }
                    }
                } footer: {
                    Text("To stop this iPhone from getting in, you can also remove it in PC Remote on your PC.")
                }
                .listRowBackground(Theme.panel)
            }
            .scrollContentBackground(.hidden)
            .background(Theme.bg)
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .confirmationDialog("Forget \(pc.name)?", isPresented: $askForget, titleVisibility: .visible) {
                Button("Forget it", role: .destructive) { dismiss(); forget() }
            } message: { Text("You'll need to scan the code again to use it.") }
            .confirmationDialog("Sign out?", isPresented: $askOut, titleVisibility: .visible) {
                Button("Sign out", role: .destructive) { link.signOut(); dismiss(); forget() }
            } message: { Text("You'll need to sign in and scan the code again.") }
        }
    }
}
