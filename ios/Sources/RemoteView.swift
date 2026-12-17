import SwiftUI

private struct ScreenSurface: UIViewRepresentable {
    @ObservedObject var session: Session
    let direct: Bool
    let speed: Double
    let keyboard: CGFloat

    func makeUIView(context: Context) -> ScreenView {
        let v = ScreenView(player: session.player)
        v.session = session
        return v
    }

    func updateUIView(_ v: ScreenView, context: Context) {
        v.direct = direct
        v.speed = speed
        v.videoSize = session.videoSize
        v.keyboard = keyboard
    }
}

private struct PadSurface: UIViewRepresentable {
    let session: Session
    let speed: Double

    func makeUIView(context: Context) -> TouchView {
        let v = TouchView(frame: .zero)
        v.session = session
        v.isAccessibilityElement = true
        v.accessibilityLabel = "Trackpad"
        v.accessibilityIdentifier = "trackpad"
        v.accessibilityTraits = .allowsDirectInteraction
        return v
    }

    func updateUIView(_ v: TouchView, context: Context) { v.speed = speed }
}

/// Watching and using the PC.
struct RemoteView: View {
    @StateObject private var session: Session
    @Environment(\.scenePhase) private var scene
    @AppStorage("mode") private var modeName = TouchMode.touch.rawValue
    @AppStorage("padSpeed") private var padSpeed = 1.0
    @State private var typing = false
    @State private var keyboard: CGFloat = 0
    @State private var help = false
    private let done: (UIImage?) -> Void

    init(pc: PC, done: @escaping (UIImage?) -> Void) {
        _session = StateObject(wrappedValue: Session(pc: pc))
        self.done = done
    }

    private var mode: TouchMode { TouchMode(rawValue: modeName) ?? .touch }

    var body: some View {
        GeometryReader { g in
            let wide = g.size.width > g.size.height
            let layout = wide ? AnyLayout(HStackLayout(spacing: 0)) : AnyLayout(VStackLayout(spacing: 0))
            layout {
                ZStack {
                    ScreenSurface(session: session, direct: mode == .touch, speed: padSpeed, keyboard: wide ? keyboard : 0)
                    if mode == .game && wide && keyboard == 0 { GamePad(session: session) }
                    overlay
                }
                .frame(height: wide ? nil : min(g.size.width * session.videoSize.height / session.videoSize.width, g.size.height * 0.5))
                controls(wide: wide)
                if !wide { lower }
            }
        }
        .background(Theme.bg)
        .background(KeyboardCatcher(session: session, open: $typing).frame(width: 1, height: 1).accessibilityHidden(true))
        .ignoresSafeArea(.keyboard)
        .persistentSystemOverlays(.hidden)
        .statusBarHidden()
        .defersSystemGestures(on: .all)
        .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillChangeFrameNotification)) { n in
            let r = n.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect ?? .zero
            keyboard = max(UIScreen.main.bounds.height - r.minY, 0)
        }
        .onAppear {
            UIApplication.shared.isIdleTimerDisabled = true
            session.start()
        }
        .onDisappear {
            UIApplication.shared.isIdleTimerDisabled = false
            session.stop()
        }
        .onChange(of: scene) { _, now in
            if now == .background {
                session.stop() // iOS cuts the connection anyway, so let the PC know now
            } else if now == .active {
                session.start()
            }
        }
        .sheet(isPresented: $help) { HelpView() }
    }

    private func leave() {
        let shot = session.phase == .live ? session.player.snapshot() : nil
        session.stop()
        done(shot)
    }

    @ViewBuilder private var overlay: some View {
        switch session.phase {
        case .live:
            if let n = session.note { Text(n).padding(12).background(Theme.bg.opacity(0.9), in: RoundedRectangle(cornerRadius: 8)).padding() }
        case .connecting:
            message { ProgressView().tint(Theme.amber); Text(session.note ?? "Connecting to \(session.pc.name)…") }
        case .lost(let why):
            message { ProgressView().tint(Theme.amber); Text(why); Text("Trying again…").foregroundStyle(Theme.soft) }
        case .ended(let why):
            message { Text(why); Button("Close", action: leave).buttonStyle(.bordered).tint(Theme.text) }
        }
    }

    private func message<V: View>(@ViewBuilder _ content: () -> V) -> some View {
        VStack(spacing: 10) { content() }
            .font(.callout)
            .multilineTextAlignment(.center)
            .padding()
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(.black.opacity(0.72))
            .allowsHitTesting({ if case .ended = session.phase { return true } else { return false } }())
    }

    private func controls(wide: Bool) -> some View {
        let layout = wide ? AnyLayout(VStackLayout(spacing: 0)) : AnyLayout(HStackLayout(spacing: 0))
        return layout {
            icon("xmark", "Disconnect") { leave() }
            Spacer(minLength: 0)
            ForEach(TouchMode.allCases) { m in
                icon(m.icon, m.name, lit: mode == m) { modeName = m.rawValue }
            }
            Spacer(minLength: 0)
            icon("keyboard", "Keyboard", lit: typing) { typing.toggle() }
            Menu { shortcuts } label: { label("command") }
                .menuOrder(.fixed)
                .accessibilityLabel("Shortcuts")
                .accessibilityIdentifier("Shortcuts")
            Menu { options } label: { label("slider.horizontal.3") }
                .menuOrder(.fixed)
                .accessibilityLabel("Options")
                .accessibilityIdentifier("Options")
        }
        .padding(wide ? .vertical : .horizontal, 6)
        .frame(maxWidth: wide ? 52 : .infinity, maxHeight: wide ? .infinity : 52)
        .background(Theme.bg)
    }

    private func label(_ name: String, lit: Bool = false) -> some View {
        Image(systemName: name)
            .font(.system(size: 18, weight: .medium))
            .foregroundStyle(lit ? Theme.onAmber : Theme.text)
            .frame(width: 44, height: 44)
            .background(lit ? Theme.amber : .clear, in: RoundedRectangle(cornerRadius: 10))
            .contentShape(Rectangle())
    }

    private func icon(_ name: String, _ spoken: String, lit: Bool = false, _ act: @escaping () -> Void) -> some View {
        Button(action: act) { label(name, lit: lit) }
            .buttonStyle(.plain)
            .accessibilityLabel(spoken)
            .accessibilityIdentifier(spoken)
            .accessibilityAddTraits(lit ? .isSelected : [])
    }

    @ViewBuilder private var shortcuts: some View {
        Section("Roblox Studio") {
            Button("Play (F5)") { session.press("F5") }
            Button("Stop (Shift F5)") { session.press("ShiftLeft", "F5") }
            Button("Duplicate (Ctrl D)") { session.press("ControlLeft", "KeyD") }
            Button("Focus on part (F)") { session.press("KeyF") }
        }
        Section("Editing") {
            Button("Undo") { session.press("ControlLeft", "KeyZ") }
            Button("Redo") { session.press("ControlLeft", "KeyY") }
            Button("Copy") { session.press("ControlLeft", "KeyC") }
            Button("Paste") { session.press("ControlLeft", "KeyV") }
            Button("Save") { session.press("ControlLeft", "KeyS") }
        }
        Section("Windows") {
            Button("Switch window") { session.press("AltLeft", "Tab") }
            Button("Show desktop") { session.press("MetaLeft", "KeyD") }
            Button("Start menu") { session.press("MetaLeft") }
            Button("Escape") { session.press("Escape") }
        }
    }

    @ViewBuilder private var options: some View {
        if session.screens.count > 1 {
            Picker("Screen", selection: $session.screen) {
                ForEach(session.screens) { Text($0.name).tag($0.id) }
            }
        }
        Picker("Picture", selection: $session.picture) {
            ForEach(Picture.allCases) { Text($0.name).tag($0) }
        }
        if let d = session.delay { Text("Delay to your PC: \(d) ms") }
        Button("How to use it") { help = true }
    }

    /// What goes under the screen when the phone is upright.
    @ViewBuilder private var lower: some View {
        if mode == .game {
            GamePad(session: session)
        } else {
            ZStack(alignment: .bottom) {
                PadSurface(session: session, speed: padSpeed)
                    .background(Theme.panel, in: RoundedRectangle(cornerRadius: Theme.radius))
                    .overlay(RoundedRectangle(cornerRadius: Theme.radius).stroke(Theme.line))
                Text("Slide here to move the mouse. Tap to click.")
                    .font(.footnote)
                    .foregroundStyle(Theme.soft)
                    .padding(.bottom, 14)
                    .allowsHitTesting(false)
            }
            .padding(12)
            .padding(.bottom, max(keyboard - 34, 0))
        }
    }
}

struct HelpView: View {
    @Environment(\.dismiss) private var dismiss

    private func row(_ what: String, _ how: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(what)
            Text(how).font(.subheadline).foregroundStyle(Theme.soft)
        }
        .listRowBackground(Theme.panel)
    }

    var body: some View {
        NavigationStack {
            List {
                Section("Touch") {
                    row("Click", "Tap the spot")
                    row("Right-click", "Hold still, or tap with two fingers")
                    row("Drag or select", "Slide one finger")
                }
                Section("Trackpad") {
                    row("Move the mouse", "Slide one finger")
                    row("Right-click", "Tap with two fingers")
                    row("Drag", "Tap, then quickly touch again and slide")
                }
                Section("Both") {
                    row("Scroll", "Slide two fingers")
                    row("Zoom in to see better", "Pinch. While zoomed in, two fingers move the view.")
                    row("Ctrl, Shift, Alt", "Tap one above the keyboard, then tap a key or the screen")
                }
                Section("Game") {
                    row("Walk and look", "Left thumb walks, right thumb looks around")
                    row("Click", "Tap quickly on the right side")
                }
            }
            .scrollContentBackground(.hidden)
            .background(Theme.bg)
            .navigationTitle("How to use it")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
