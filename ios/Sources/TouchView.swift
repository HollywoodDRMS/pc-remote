import UIKit

/// Reads fingers and turns them into mouse moves, clicks and scrolling.
class TouchView: UIView {
    weak var session: Session?
    /// True when a finger means "right here on the screen". False works like a
    /// laptop trackpad.
    var direct = false
    var speed: CGFloat = 1

    private enum Two { case unsure, scroll, zoom }

    private var fingers: [UITouch] = []
    private var most = 0
    private var from = CGPoint.zero
    private var at = CGPoint.zero
    private var began: TimeInterval = 0
    private var moved = false
    private var held = false // the left button is down
    private var long: Timer?
    private var longFired = false
    private var two = Two.unsure
    private var gap: CGFloat = 1
    private var lastTap: (at: CGPoint, time: TimeInterval)?
    private var dragNext = false
    private var left = CGPoint.zero // parts of a pixel not sent yet
    private var rolled = CGPoint.zero
    private let bump = UIImpactFeedbackGenerator(style: .medium)

    override init(frame: CGRect) {
        super.init(frame: frame)
        isMultipleTouchEnabled = true
    }

    required init?(coder: NSCoder) { fatalError() }

    // The screen view fills these in.
    func spot(_ p: CGPoint) -> CGPoint? { nil }
    func zoom(by k: CGFloat, around p: CGPoint) {}
    func pan(by d: CGPoint) -> Bool { false } // false when not zoomed in

    private func middle() -> CGPoint {
        let a = fingers[0].location(in: self), b = fingers[1].location(in: self)
        return CGPoint(x: (a.x + b.x) / 2, y: (a.y + b.y) / 2)
    }

    private func spread() -> CGFloat {
        let a = fingers[0].location(in: self), b = fingers[1].location(in: self)
        return max(hypot(a.x - b.x, a.y - b.y), 1)
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        let now = ProcessInfo.processInfo.systemUptime
        for t in touches where fingers.count < 2 { fingers.append(t) }
        if most == 0 {
            from = fingers[0].location(in: self)
            at = from
            began = now
            moved = false
            longFired = false
            two = .unsure
            left = .zero
            rolled = .zero
            dragNext = false
            if let l = lastTap, now - l.time < 0.3, hypot(l.at.x - from.x, l.at.y - from.y) < 40 { dragNext = !direct }
            if direct {
                let t = Timer(timeInterval: 0.45, repeats: false) { [weak self] _ in MainActor.assumeIsolated { self?.longPress() } }
                RunLoop.main.add(t, forMode: .common)
                long = t
            }
        }
        most = max(most, fingers.count)
        if fingers.count == 2 {
            long?.invalidate()
            if held { release() }
            at = middle()
            from = at
            gap = spread()
        }
    }

    private func longPress() {
        guard fingers.count == 1, !moved, let p = spot(from) else { return }
        longFired = true
        bump.impactOccurred()
        session?.move(p)
        session?.click("right")
    }

    private func release() {
        held = false
        session?.button("left", false)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard let s = session else { return }
        if fingers.count == 2 {
            twoFingers(s)
            return
        }
        guard fingers.count == 1, most == 1, !longFired else { return }
        let p = fingers[0].location(in: self)
        if !moved {
            guard hypot(p.x - from.x, p.y - from.y) > (direct ? 9 : 4) else { return }
            moved = true
            long?.invalidate()
            if direct {
                guard let a = spot(from) else { return }
                s.move(a)
                s.button("left", true)
                held = true
            } else {
                at = p
                if dragNext {
                    s.button("left", true)
                    held = true
                }
            }
        }
        if direct {
            if held, let q = spot(p) { s.move(q) }
            return
        }
        // Like a laptop: slow moves are precise, quick ones go further.
        let dx = p.x - at.x, dy = p.y - at.y
        at = p
        let k = speed * (1.1 + min(hypot(dx, dy) / 9, 2.4))
        left.x += dx * k
        left.y += dy * k
        let x = left.x.rounded(.towardZero), y = left.y.rounded(.towardZero)
        left.x -= x
        left.y -= y
        s.nudge(Int(x), Int(y))
    }

    private func twoFingers(_ s: Session) {
        let m = middle(), g = spread()
        if two == .unsure {
            if abs(g - gap) > 22 {
                two = .zoom
            } else if hypot(m.x - from.x, m.y - from.y) > 8 {
                two = .scroll
            } else {
                return
            }
            at = m
            gap = g
            moved = true
        }
        let d = CGPoint(x: m.x - at.x, y: m.y - at.y)
        at = m
        if two == .zoom {
            zoom(by: g / gap, around: m)
            gap = g
            _ = pan(by: d)
            return
        }
        if pan(by: d) { return }
        rolled.x += d.x * -3
        rolled.y += d.y * 3
        // One click of a mouse wheel is 120. Quarter steps feel smooth.
        let x = Int(rolled.x / 30) * 30, y = Int(rolled.y / 30) * 30
        rolled.x -= CGFloat(x)
        rolled.y -= CGFloat(y)
        s.wheel(x, y)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) { lift(touches, tapped: true) }
    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) { lift(touches, tapped: false) }

    private func lift(_ touches: Set<UITouch>, tapped: Bool) {
        fingers.removeAll { touches.contains($0) }
        guard fingers.isEmpty else { return }
        long?.invalidate()
        let count = most
        most = 0
        if held {
            release()
            return
        }
        let now = ProcessInfo.processInfo.systemUptime
        guard tapped, !moved, !longFired, now - began < 0.45, let s = session else { return }
        if count == 2 {
            if direct { if let p = spot(from) { s.move(p) } }
            s.click("right")
            return
        }
        var spotAt = from
        // A second quick tap lands exactly on the first, so it counts as a double-click.
        if let l = lastTap, now - l.time < 0.45, hypot(l.at.x - from.x, l.at.y - from.y) < 28 { spotAt = l.at }
        if direct {
            guard let p = spot(spotAt) else { return }
            s.move(p)
        }
        s.click()
        lastTap = (spotAt, now)
    }
}

/// The PC's screen. Pinch to zoom in on it.
final class ScreenView: TouchView {
    private let holder = UIView()
    private var scale: CGFloat = 1
    private var shift = CGPoint.zero
    var lastSpot: CGFloat = 0.5 // how far down the last tap was, so the keyboard doesn't cover it

    var videoSize = CGSize(width: 1920, height: 1080) { didSet { if videoSize != oldValue { setNeedsLayout() } } }
    var keyboard: CGFloat = 0 { didSet { if keyboard != oldValue { setNeedsLayout() } } }

    init(player: VideoPlayer) {
        super.init(frame: .zero)
        clipsToBounds = true
        backgroundColor = .black
        holder.isUserInteractionEnabled = false
        holder.layer.addSublayer(player.layer)
        addSubview(holder)
        isAccessibilityElement = true
        accessibilityLabel = "Your PC's screen"
        accessibilityIdentifier = "pcScreen"
        accessibilityTraits = .allowsDirectInteraction
    }

    required init?(coder: NSCoder) { fatalError() }

    private var fitted: CGRect {
        let k = min(bounds.width / videoSize.width, bounds.height / videoSize.height)
        let s = CGSize(width: videoSize.width * k, height: videoSize.height * k)
        return CGRect(x: (bounds.width - s.width) / 2, y: (bounds.height - s.height) / 2, width: s.width, height: s.height)
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard bounds.width > 0, videoSize.width > 0 else { return }
        let f = fitted
        let w = f.width * scale, h = f.height * scale
        // Keep the edges of the picture at or beyond the edges of the view.
        let spareX = max((w - bounds.width) / 2, 0), spareY = max((h - bounds.height) / 2, 0)
        shift.x = min(max(shift.x, -spareX), spareX)
        shift.y = min(max(shift.y, -spareY), spareY)
        var r = CGRect(x: bounds.midX - w / 2 + shift.x, y: bounds.midY - h / 2 + shift.y, width: w, height: h)
        if keyboard > 0 {
            // Slide up so what you last tapped sits above the keyboard.
            let room = bounds.height - keyboard
            let y = r.minY + r.height * lastSpot
            if y > room * 0.6 { r.origin.y -= min(y - room * 0.6, max(r.maxY - room, 0)) }
        }
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        holder.frame = r
        holder.layer.sublayers?.first?.frame = holder.bounds
        CATransaction.commit()
    }

    override func spot(_ p: CGPoint) -> CGPoint? {
        let r = holder.frame
        guard r.width > 0, r.height > 0, r.insetBy(dx: -14, dy: -14).contains(p) || dragging else { return nil }
        let q = CGPoint(x: min(max((p.x - r.minX) / r.width, 0), 1), y: min(max((p.y - r.minY) / r.height, 0), 1))
        lastSpot = q.y
        return q
    }

    private var dragging = false

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        dragging = true // once a drag starts on the picture it may run off its edge
        super.touchesMoved(touches, with: event)
        dragging = false
    }

    override func zoom(by k: CGFloat, around p: CGPoint) {
        let new = min(max(scale * k, 1), 6)
        let c = CGPoint(x: bounds.midX + shift.x, y: bounds.midY + shift.y)
        let real = new / scale
        shift.x = p.x - (p.x - c.x) * real - bounds.midX
        shift.y = p.y - (p.y - c.y) * real - bounds.midY
        scale = new
        setNeedsLayout()
    }

    override func pan(by d: CGPoint) -> Bool {
        guard scale > 1.01 else { return false }
        shift.x += d.x
        shift.y += d.y
        setNeedsLayout()
        return true
    }
}
