import XCTest

/// Uses the app like a person would, against the demo PC running on the same Mac.
final class RemoteTests: XCTestCase {
    private let app = XCUIApplication()
    private let shots = "/tmp/shots"

    override func setUp() {
        continueAfterFailure = true // each run is slow, so learn as much as possible
        try? FileManager.default.createDirectory(atPath: shots, withIntermediateDirectories: true)
    }

    private func shot(_ name: String) {
        Thread.sleep(forTimeInterval: 0.8)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(shots)/\(name).png"))
    }

    /// Taps where the key is. A plain tap() fails on keyboards with a bar above them.
    private func key(_ k: String) {
        poke(app.keys[k], k)
    }

    private func poke(_ e: XCUIElement, _ what: String) {
        XCTAssertTrue(e.waitForExistence(timeout: 10), "can't find \(what)")
        e.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
    }

    private func log() -> String { (try? String(contentsOfFile: "/tmp/demo/log.txt", encoding: .utf8)) ?? "" }

    private func expect(_ line: String, _ why: String) {
        for _ in 0..<30 {
            if log().contains(line) { return }
            Thread.sleep(forTimeInterval: 0.2)
        }
        XCTFail("\(why): never saw '\(line)'. Log ends: \(log().suffix(700))")
    }

    func testEverything() throws {
        XCUIDevice.shared.orientation = .portrait
        app.launchEnvironment["PCREMOTE_DEMO"] = "signin"
        app.launch()
        shot("1-setup")
        app.terminate()

        app.launchEnvironment["PCREMOTE_DEMO"] = "on"
        app.launch()
        let code = try String(contentsOfFile: "/tmp/demo/code.txt", encoding: .utf8)
        app.buttons["Type it instead"].tap()
        // A wrong code first
        func enter(_ c: String) {
            let a = app.textFields["address"]
            XCTAssertTrue(a.waitForExistence(timeout: 5))
            a.tap(); a.typeText("127.0.0.1")
            app.textFields["code"].tap(); app.textFields["code"].typeText(c)
            app.buttons["Add PC"].tap()
        }
        enter("00000000")
        XCTAssertTrue(app.staticTexts["problem"].waitForExistence(timeout: 10))
        shot("2-wrong-code")
        app.buttons["Type it instead"].tap()
        enter(code)
        XCTAssertTrue(app.buttons["Control my PC"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["Ready"].waitForExistence(timeout: 10))

        poke(app.buttons["Control my PC"], "Control my PC")
        let pc = app.descendants(matching: .any)["pcScreen"].firstMatch
        XCTAssertTrue(pc.waitForExistence(timeout: 10))
        // The picture has to really arrive, not just the connection
        let waiting = app.staticTexts["Connecting to DEMO-PC…"]
        XCTAssertTrue(waiting.waitForNonExistence(timeout: 60), "the live picture never came")
        shot("3-upright")

        // Touch: a tap lands where the finger was
        poke(app.buttons["Touch"], "Touch")
        pc.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.5)).tap()
        expect("DID move 0.25", "tap")
        expect("DID button left false", "tap")
        pc.coordinate(withNormalizedOffset: CGVector(dx: 0.75, dy: 0.5)).press(forDuration: 0.8)
        expect("DID button right false", "hold for right-click")

        // Trackpad under the screen
        poke(app.buttons["Trackpad"], "Trackpad")
        let pad = app.descendants(matching: .any)["trackpad"].firstMatch
        pad.swipeRight()
        expect("DID nudge", "trackpad")

        // Keyboard with Ctrl
        poke(app.buttons["Keyboard"], "Keyboard")
        XCTAssertTrue(app.buttons["key-ControlLeft"].waitForExistence(timeout: 5))
        key("h"); key("i")
        expect("DID text \"h\"", "typing")
        poke(app.buttons["key-ControlLeft"], "key-ControlLeft")
        shot("4-keyboard")
        key("s")
        expect("DID key ControlLeft true\nDID key KeyS true\nDID key KeyS false\nDID key ControlLeft false", "Ctrl S")
        poke(app.buttons["key-Escape"], "key-Escape")
        expect("DID key Escape true", "Esc")
        poke(app.buttons["Keyboard"], "Keyboard")

        XCUIDevice.shared.orientation = .landscapeLeft
        Thread.sleep(forTimeInterval: 1.5)
        poke(app.buttons["Touch"], "Touch")
        shot("5-sideways")
        poke(app.buttons["Shortcuts"], "Shortcuts")
        shot("6-shortcuts")
        poke(app.buttons["Stop (Shift F5)"], "Stop")
        expect("DID key ShiftLeft true\nDID key F5 true\nDID key F5 false\nDID key ShiftLeft false", "shortcut")
        poke(app.buttons["Game"], "Game")
        XCTAssertTrue(app.descendants(matching: .any)["pad-stick"].firstMatch.waitForExistence(timeout: 5))
        shot("7-game")
        let stick = app.descendants(matching: .any)["pad-stick"].firstMatch
        let mid = stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        mid.press(forDuration: 0.2, thenDragTo: stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.05)))
        expect("DID key KeyW true", "walk")
        expect("DID key KeyW false", "stop walking")
        poke(app.descendants(matching: .any)["pad-Jump"].firstMatch, "Jump")
        expect("DID key Space false", "jump")
        poke(app.buttons["Keyboard"], "Keyboard")
        Thread.sleep(forTimeInterval: 1)
        shot("8-sideways-keyboard")
        poke(app.buttons["hideKeyboard"], "Hide keyboard")
        XCTAssertTrue(app.buttons["hideKeyboard"].waitForNonExistence(timeout: 10), "the keyboard didn't close")
        poke(app.buttons["Disconnect"], "Disconnect")

        XCUIDevice.shared.orientation = .portrait
        XCTAssertTrue(app.buttons["Files"].waitForExistence(timeout: 5))
        Thread.sleep(forTimeInterval: 1)
        shot("9-home")
        poke(app.buttons["Files"], "Files")
        XCTAssertTrue(app.staticTexts["notes.txt"].waitForExistence(timeout: 10))
        shot("10-files")
        poke(app.staticTexts["notes.txt"], "notes.txt")
        let words = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'Copied from' OR value CONTAINS 'Copied from'")).firstMatch
        let read = words.waitForExistence(timeout: 25)
        shot("11-file-open")
        XCTAssertTrue(read, "the opened file looks empty")

        app.terminate()
        app.launchEnvironment["PCREMOTE_SEND"] = "1"
        app.launch()
        poke(app.buttons["Files"], "Files")
        XCTAssertTrue(app.staticTexts["sent"].waitForExistence(timeout: 20), "the file never arrived")
        shot("12-sent")
        expect("saved From my phone.bin (700000 bytes)", "send a file")
    }
}
