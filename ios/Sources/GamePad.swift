import SwiftUI
import UIKit

/// Holds something down for as long as a finger is on it.
private final class HoldView: UIView {
    var change: (Bool) -> Void = { _ in }
    private var down = false

    private func mark(_ on: Bool) {
        guard on != down else { return }
        down = on
        change(on)
    }

    override func touchesBegan(_ t: Set<UITouch>, with e: UIEvent?) { mark(true) }
    override func touchesEnded(_ t: Set<UITouch>, with e: UIEvent?) { mark(false) }
    override func touchesCancelled(_ t: Set<UITouch>, with e: UIEvent?) { mark(false) }
    override func didMoveToWindow() { if window == nil { mark(false) } }
}

private struct Hold: UIViewRepresentable {
    let change: (Bool) -> Void
    func makeUIView(context: Context) -> HoldView { HoldView() }
    func updateUIView(_ v: HoldView, context: Context) { v.change = change }
}

private struct PadButton: View {
    let title: String
    var wide: CGFloat = 54
    let spoken: String
    let change: (Bool) -> Void
    @State private var down = false

    var body: some View {
        Text(title)
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(down ? Theme.onAmber : Theme.text)
            .frame(width: wide, height: wide)
            .background(Circle().fill(down ? Theme.amber : Theme.bg.opacity(0.62)))
            .overlay(Circle().stroke(Theme.text.opacity(0.28)))
            .overlay(Hold { on in
                down = on
                if on { UIImpactFeedbackGenerator(style: .light).impactOccurred() }
                change(on)
            }.clipShape(Circle()))
            .accessibilityElement()
            .accessibilityLabel(spoken)
            .accessibilityIdentifier("pad-\(title)")
            .accessibilityAddTraits(.isButton)
    }
}

/// The left thumb: walks with W, A, S and D.
private final class StickView: UIView {
    var report: (Set<String>) -> Void = { _ in }
    private let knob = UIView()
    private var now: Set<String> = []

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = UIColor(Theme.bg.opacity(0.5))
        layer.borderColor = UIColor(Theme.text.opacity(0.28)).cgColor
        layer.borderWidth = 1
        knob.backgroundColor = UIColor(Theme.text.opacity(0.8))
        knob.isUserInteractionEnabled = false
        addSubview(knob)
        isAccessibilityElement = true
        accessibilityLabel = "Walk"
        accessibilityIdentifier = "pad-stick"
        accessibilityTraits = .allowsDirectInteraction
    }

    required init?(coder: NSCoder) { fatalError() }

    override func layoutSubviews() {
        super.layoutSubviews()
        layer.cornerRadius = bounds.width / 2
        knob.bounds = CGRect(x: 0, y: 0, width: 52, height: 52)
        knob.layer.cornerRadius = 26
        if now.isEmpty { knob.center = CGPoint(x: bounds.midX, y: bounds.midY) }
    }

    private func push(_ t: UITouch) {
        let p = t.location(in: self)
        var x = p.x - bounds.midX, y = p.y - bounds.midY
        let d = hypot(x, y), reach = bounds.width / 2 - 14
        if d > reach { x *= reach / d; y *= reach / d }
        knob.center = CGPoint(x: bounds.midX + x, y: bounds.midY + y)
        var k: Set<String> = []
        if d > 14 {
            // Eight directions: a key counts once the push leans its way enough.
            let nx = x / hypot(x, y), ny = y / hypot(x, y)
            if ny < -0.38 { k.insert("KeyW") }
            if ny > 0.38 { k.insert("KeyS") }
            if nx < -0.38 { k.insert("KeyA") }
            if nx > 0.38 { k.insert("KeyD") }
        }
        if k != now { now = k; report(k) }
    }

    private func letGo() {
        if !now.isEmpty { now = []; report([]) }
        UIView.animate(withDuration: 0.12) { self.knob.center = CGPoint(x: self.bounds.midX, y: self.bounds.midY) }
    }

    override func touchesBegan(_ t: Set<UITouch>, with e: UIEvent?) { if let f = t.first { push(f) } }
    override func touchesMoved(_ t: Set<UITouch>, with e: UIEvent?) { if let f = t.first { push(f) } }
    override func touchesEnded(_ t: Set<UITouch>, with e: UIEvent?) { letGo() }
    override func touchesCancelled(_ t: Set<UITouch>, with e: UIEvent?) { letGo() }
    override func didMoveToWindow() { if window == nil, !now.isEmpty { now = []; report([]) } }
}

private struct Stick: UIViewRepresentable {
    let session: Session
    final class Held { var keys: Set<String> = [] }
    func makeCoordinator() -> Held { Held() }
    func makeUIView(context: Context) -> StickView { StickView() }
    func updateUIView(_ v: StickView, context: Context) {
        let held = context.coordinator
        v.report = { [weak session] want in
            held.keys.subtracting(want).forEach { session?.key($0, false) }
            want.subtracting(held.keys).forEach { session?.key($0, true) }
            held.keys = want
        }
    }
}

/// The right thumb: looks around. A quick tap clicks.
private final class LookView: UIView {
    weak var session: Session?
    var speed: CGFloat = 1
    var holdRight = true
    private var finger: UITouch?
    private var last = CGPoint.zero
    private var start = CGPoint.zero
    private var began: TimeInterval = 0
    private var looking = false
    private var pressed = false
    private var left = CGPoint.zero

    override init(frame: CGRect) {
        super.init(frame: frame)
        isAccessibilityElement = true
        accessibilityLabel = "Look around"
        accessibilityIdentifier = "pad-look"
        accessibilityTraits = .allowsDirectInteraction
    }

    required init?(coder: NSCoder) { fatalError() }

    override func touchesBegan(_ t: Set<UITouch>, with e: UIEvent?) {
        guard finger == nil, let f = t.first else { return }
        finger = f
        start = f.location(in: self)
        last = start
        began = ProcessInfo.processInfo.systemUptime
        looking = false
        left = .zero
    }

    override func touchesMoved(_ t: Set<UITouch>, with e: UIEvent?) {
        guard let f = finger, t.contains(f), let s = session else { return }
        let p = f.location(in: self)
        if !looking {
            guard hypot(p.x - start.x, p.y - start.y) > 5 else { return }
            looking = true
            last = p
            if holdRight { s.button("right", true); pressed = true }
        }
        left.x += (p.x - last.x) * 2.2 * speed
        left.y += (p.y - last.y) * 2.2 * speed
        last = p
        let x = left.x.rounded(.towardZero), y = left.y.rounded(.towardZero)
        left.x -= x
        left.y -= y
        s.nudge(Int(x), Int(y))
    }

    private func done(_ t: Set<UITouch>, tap: Bool) {
        guard let f = finger, t.contains(f) else { return }
        finger = nil
        if pressed { session?.button("right", false); pressed = false }
        if tap, !looking, ProcessInfo.processInfo.systemUptime - began < 0.3 { session?.click() }
    }

    override func touchesEnded(_ t: Set<UITouch>, with e: UIEvent?) { done(t, tap: true) }
    override func touchesCancelled(_ t: Set<UITouch>, with e: UIEvent?) { done(t, tap: false) }
    override func didMoveToWindow() { if window == nil, pressed { session?.button("right", false); pressed = false } }
}

private struct Look: UIViewRepresentable {
    let session: Session
    let speed: Double
    let holdRight: Bool
    func makeUIView(context: Context) -> LookView { LookView() }
    func updateUIView(_ v: LookView, context: Context) {
        v.session = session
        v.speed = speed
        v.holdRight = holdRight
    }
}

struct GamePad: View {
    let session: Session
    @AppStorage("lookSpeed") private var lookSpeed = 1.0
    @AppStorage("lookRight") private var lookRight = true

    private func key(_ title: String, _ code: String, _ spoken: String, wide: CGFloat = 54) -> some View {
        PadButton(title: title, wide: wide, spoken: spoken) { session.key(code, $0) }
    }

    var body: some View {
        GeometryReader { g in
            ZStack {
                HStack(spacing: 0) {
                    Color.clear.frame(width: g.size.width * 0.38).allowsHitTesting(false)
                    Look(session: session, speed: lookSpeed, holdRight: lookRight)
                }
                HStack(spacing: 8) {
                    ForEach(1..<6) { n in key("\(n)", "Digit\(n)", "Slot \(n)", wide: 42) }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
                .padding(.top, 8)
                VStack(alignment: .leading, spacing: 12) {
                    key("Run", "ShiftLeft", "Run, Shift")
                    Stick(session: session).frame(width: 132, height: 132)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                .padding([.leading, .bottom], 14)
                Grid(horizontalSpacing: 10, verticalSpacing: 10) {
                    GridRow {
                        key("Q", "KeyQ", "Q")
                        key("R", "KeyR", "R")
                        PadButton(title: "Click", spoken: "Left click") { session.button("left", $0) }
                    }
                    GridRow {
                        key("F", "KeyF", "F")
                        key("E", "KeyE", "E")
                        key("Jump", "Space", "Jump, Space", wide: 68)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
                .padding([.trailing, .bottom], 14)
            }
        }
    }
}
