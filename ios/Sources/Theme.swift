import SwiftUI

/// The same look as the window on the PC.
enum Theme {
    static let bg = Color(hex: 0x15171a)
    static let panel = Color(hex: 0x1e2125)
    static let line = Color(hex: 0x2d3137)
    static let text = Color(hex: 0xeceae4)
    static let soft = Color(hex: 0xa3a5a6)
    static let amber = Color(hex: 0xf0a43c)
    static let onAmber = Color(hex: 0x22180a)
    static let live = Color(hex: 0x62c27f)
    static let bad = Color(hex: 0xec7a6c)
    static let radius: CGFloat = 12
    static let gutter: CGFloat = 20
}

extension Color {
    init(hex: UInt32) {
        self.init(red: Double((hex >> 16) & 0xff) / 255, green: Double((hex >> 8) & 0xff) / 255, blue: Double(hex & 0xff) / 255)
    }
}

struct MainButton: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.headline)
            .foregroundStyle(Theme.onAmber)
            .frame(maxWidth: .infinity, minHeight: 50)
            .background(Theme.amber.opacity(configuration.isPressed ? 0.8 : 1), in: RoundedRectangle(cornerRadius: Theme.radius))
            .opacity(enabled ? 1 : 0.45)
    }
}

struct QuietButton: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.body.weight(.medium))
            .foregroundStyle(Theme.text)
            .frame(maxWidth: .infinity, minHeight: 50)
            .background(Theme.panel, in: RoundedRectangle(cornerRadius: Theme.radius))
            .overlay(RoundedRectangle(cornerRadius: Theme.radius).stroke(Theme.line))
            .opacity(configuration.isPressed ? 0.7 : 1)
    }
}

struct Lamp: View {
    var color: Color
    var body: some View {
        Circle().fill(color).frame(width: 10, height: 10).accessibilityHidden(true)
    }
}
