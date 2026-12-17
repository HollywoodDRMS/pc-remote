import SwiftUI
import UIKit

/// An invisible text box that sends what you type straight to the PC.
final class KeyCatcher: UIView, UIKeyInput {
    weak var session: Session?
    var closed: () -> Void = {}
    private let bar = KeyBar()

    override init(frame: CGRect) {
        super.init(frame: frame)
        bar.hide = { [weak self] in _ = self?.resignFirstResponder() }
        bar.tap = { [weak self] k in
            guard let s = self?.session else { return }
            if KeyBar.sticky.contains(k) { s.arm(k) } else { s.press(k) }
            self?.bar.light(s.armed)
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    var hasText: Bool { true }
    var autocorrectionType: UITextAutocorrectionType = .no
    var autocapitalizationType: UITextAutocapitalizationType = .none
    var spellCheckingType: UITextSpellCheckingType = .no
    var smartQuotesType: UITextSmartQuotesType = .no
    var smartDashesType: UITextSmartDashesType = .no
    var smartInsertDeleteType: UITextSmartInsertDeleteType = .no
    var keyboardAppearance: UIKeyboardAppearance = .dark
    var keyboardType: UIKeyboardType = .asciiCapable

    override var canBecomeFirstResponder: Bool { true }
    override var inputAccessoryView: UIView? { bar }

    func insertText(_ text: String) {
        session?.type(text)
        bar.light(session?.armed ?? [])
    }

    func deleteBackward() {
        session?.press("Backspace")
        bar.light(session?.armed ?? [])
    }

    override func resignFirstResponder() -> Bool {
        let r = super.resignFirstResponder()
        if r { closed() }
        return r
    }
}

/// The row above the keyboard with the keys an iPhone doesn't have.
final class KeyBar: UIInputView {
    static let sticky: Set<String> = ["ControlLeft", "ShiftLeft", "AltLeft", "MetaLeft"]
    private static let keys: [(String, String, String)] = [
        ("Esc", "Escape", "Escape"), ("Tab", "Tab", "Tab"), ("Ctrl", "ControlLeft", "Control"), ("Shift", "ShiftLeft", "Shift"),
        ("Alt", "AltLeft", "Alt"), ("Win", "MetaLeft", "Windows key"),
        ("←", "ArrowLeft", "Left arrow"), ("↑", "ArrowUp", "Up arrow"), ("↓", "ArrowDown", "Down arrow"), ("→", "ArrowRight", "Right arrow"),
        ("Del", "Delete", "Delete"), ("Home", "Home", "Home"), ("End", "End", "End"), ("PgUp", "PageUp", "Page up"), ("PgDn", "PageDown", "Page down"),
    ] + (1...12).map { ("F\($0)", "F\($0)", "F\($0)") }

    var tap: (String) -> Void = { _ in }
    var hide: () -> Void = {}
    private var buttons: [String: UIButton] = [:]

    init() {
        super.init(frame: CGRect(x: 0, y: 0, width: 320, height: 50), inputViewStyle: .keyboard)
        let scroll = UIScrollView()
        scroll.showsHorizontalScrollIndicator = false
        scroll.translatesAutoresizingMaskIntoConstraints = false
        let row = UIStackView()
        row.spacing = 6
        row.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scroll)
        scroll.addSubview(row)
        for (title, code, spoken) in Self.keys {
            let b = UIButton(type: .custom)
            b.setTitle(title, for: .normal)
            b.titleLabel?.font = .systemFont(ofSize: 15, weight: .medium)
            b.layer.cornerRadius = 7
            b.accessibilityLabel = spoken
            b.accessibilityIdentifier = "key-\(code)"
            b.addAction(UIAction { [weak self] _ in self?.tap(code) }, for: .touchUpInside)
            b.heightAnchor.constraint(equalToConstant: 38).isActive = true
            b.widthAnchor.constraint(greaterThanOrEqualToConstant: 46).isActive = true
            buttons[code] = b
            row.addArrangedSubview(b)
        }
        // Always in reach: sideways, the keyboard covers the button that opened it.
        let hide = UIButton(type: .system)
        hide.setImage(UIImage(systemName: "keyboard.chevron.compact.down"), for: .normal)
        hide.tintColor = UIColor(Theme.text)
        hide.accessibilityLabel = "Hide keyboard"
        hide.accessibilityIdentifier = "hideKeyboard"
        hide.addAction(UIAction { [weak self] _ in self?.hide() }, for: .touchUpInside)
        hide.translatesAutoresizingMaskIntoConstraints = false
        addSubview(hide)
        NSLayoutConstraint.activate([
            hide.trailingAnchor.constraint(equalTo: safeAreaLayoutGuide.trailingAnchor), hide.topAnchor.constraint(equalTo: topAnchor),
            hide.bottomAnchor.constraint(equalTo: bottomAnchor), hide.widthAnchor.constraint(equalToConstant: 54),
            scroll.leadingAnchor.constraint(equalTo: safeAreaLayoutGuide.leadingAnchor), scroll.trailingAnchor.constraint(equalTo: hide.leadingAnchor),
            scroll.topAnchor.constraint(equalTo: topAnchor), scroll.bottomAnchor.constraint(equalTo: bottomAnchor),
            row.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 8),
            row.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -8),
            row.centerYAnchor.constraint(equalTo: scroll.centerYAnchor),
        ])
        light([])
    }

    required init?(coder: NSCoder) { fatalError() }

    /// Shows which of Ctrl, Shift, Alt and Win are waiting for the next key.
    func light(_ on: Set<String>) {
        for (code, b) in buttons {
            let lit = on.contains(code)
            b.backgroundColor = UIColor(lit ? Theme.amber : Theme.line)
            b.setTitleColor(UIColor(lit ? Theme.onAmber : Theme.text), for: .normal)
            b.accessibilityTraits = lit ? [.button, .selected] : .button
        }
    }
}

struct KeyboardCatcher: UIViewRepresentable {
    let session: Session
    @Binding var open: Bool

    func makeUIView(context: Context) -> KeyCatcher {
        let v = KeyCatcher()
        v.session = session
        v.closed = { DispatchQueue.main.async { open = false } }
        return v
    }

    func updateUIView(_ v: KeyCatcher, context: Context) {
        let want = open
        guard want != v.isFirstResponder else { return }
        DispatchQueue.main.async {
            if want { _ = v.becomeFirstResponder() } else { _ = v.resignFirstResponder() }
        }
    }
}
