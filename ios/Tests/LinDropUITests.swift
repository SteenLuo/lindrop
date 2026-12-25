import XCTest

final class LinDropUITests: XCTestCase {
    func testDirectConversationWithSharedCore() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--lindrop-ui-test"]
        app.launch()

        let connect = app.buttons["connect-address"]
        XCTAssertTrue(connect.waitForExistence(timeout: 15))
        connect.tap()
        let address = app.textFields["entry-value"]
        XCTAssertTrue(address.waitForExistence(timeout: 5))
        address.tap()
        address.typeText("127.0.0.1:18776")
        app.buttons["entry-save"].tap()

        let peer = app.buttons["peer-LinDrop Fixture"]
        XCTAssertTrue(peer.waitForExistence(timeout: 20))
        XCTAssertTrue(peer.label.contains("直连") || peer.staticTexts["直连"].exists)
        peer.tap()

        let incoming = app.staticTexts["Message from desktop fixture"]
        XCTAssertTrue(incoming.waitForExistence(timeout: 30))
        let accept = app.buttons["接收"]
        XCTAssertTrue(accept.waitForExistence(timeout: 30))
        accept.tap()
        XCTAssertTrue(app.buttons["查看文件"].waitForExistence(timeout: 30))

        let draft = app.descendants(matching: .any)["message-draft"].firstMatch
        XCTAssertTrue(draft.exists)
        draft.tap()
        draft.typeText("Message from iPhone")
        app.buttons["message-send"].tap()
        XCTAssertTrue(app.staticTexts["Message from iPhone"].waitForExistence(timeout: 20))
    }
}
