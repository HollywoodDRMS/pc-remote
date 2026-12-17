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
        let b = app.keys[k]
        XCTAssertTrue(b.waitForExistence(timeout: 10), "no \(k) key")
        b.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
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

        app.buttons["Control my PC"].tap()
        let pc = app.descendants(matching: .any)["pcScreen"].firstMatch
        XCTAssertTrue(pc.waitForExistence(timeout: 10))
        // The picture has to really arrive, not just the connection
        let waiting = app.staticTexts["Connecting to DEMO-PC…"]
        XCTAssertTrue(waiting.waitForNonExistence(timeout: 60), "the live picture never came")
        shot("3-upright")

        // Touch: a tap lands where the finger was
        app.buttons["Touch"].tap()
        pc.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.5)).tap()
        expect("DID move 0.25", "tap")
        expect("DID button left false", "tap")
        pc.coordinate(withNormalizedOffset: CGVector(dx: 0.75, dy: 0.5)).press(forDuration: 0.8)
        expect("DID button right false", "hold for right-click")

        // Trackpad under the screen
        app.buttons["Trackpad"].tap()
        let pad = app.descendants(matching: .any)["trackpad"].firstMatch
        pad.swipeRight()
        expect("DID nudge", "trackpad")

        // Keyboard with Ctrl
        app.buttons["Keyboard"].tap()
        XCTAssertTrue(app.buttons["key-ControlLeft"].waitForExistence(timeout: 5))
        key("h"); key("i")
        expect("DID text \"h\"", "typing")
        app.buttons["key-ControlLeft"].tap()
        shot("4-keyboard")
        key("s")
        expect("DID key ControlLeft true\nDID key KeyS true\nDID key KeyS false\nDID key ControlLeft false", "Ctrl S")
        app.buttons["key-Escape"].tap()
        expect("DID key Escape true", "Esc")
        app.buttons["Keyboard"].tap()

        XCUIDevice.shared.orientation = .landscapeLeft
        Thread.sleep(forTimeInterval: 1.5)
        app.buttons["Touch"].tap()
        shot("5-sideways")
        app.buttons["Shortcuts"].tap()
        shot("6-shortcuts")
        app.buttons["Save"].tap()
        app.buttons["Game"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["pad-stick"].firstMatch.waitForExistence(timeout: 5))
        shot("7-game")
        let stick = app.descendants(matching: .any)["pad-stick"].firstMatch
        let mid = stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        mid.press(forDuration: 0.2, thenDragTo: stick.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.05)))
        expect("DID key KeyW true", "walk")
        expect("DID key KeyW false", "stop walking")
        app.descendants(matching: .any)["pad-Jump"].firstMatch.tap()
        expect("DID key Space false", "jump")
        app.buttons["Keyboard"].tap()
        Thread.sleep(forTimeInterval: 1)
        shot("8-sideways-keyboard")
        app.buttons["Keyboard"].tap()
        app.buttons["Disconnect"].tap()

        XCUIDevice.shared.orientation = .portrait
        XCTAssertTrue(app.buttons["Files"].waitForExistence(timeout: 5))
        Thread.sleep(forTimeInterval: 1)
        shot("9-home")
        app.buttons["Files"].tap()
        XCTAssertTrue(app.staticTexts["notes.txt"].waitForExistence(timeout: 10))
        shot("10-files")
        app.staticTexts["notes.txt"].tap()
        Thread.sleep(forTimeInterval: 2.5)
        shot("11-file-open")
    }
}
