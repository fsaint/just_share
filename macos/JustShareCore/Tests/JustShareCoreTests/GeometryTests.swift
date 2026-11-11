import XCTest
@testable import JustShareCore

final class GeometryTests: XCTestCase {
    func testDisplayLocalRectFlipsYOnPrimary() {
        let r = displayLocalRect(selection: CGRect(x: 100, y: 700, width: 200, height: 100),
                                 screenFrame: CGRect(x: 0, y: 0, width: 1440, height: 900))
        XCTAssertEqual(r, CGRect(x: 100, y: 100, width: 200, height: 100))
    }

    func testDisplayLocalRectOnSecondaryScreenToTheLeft() {
        let r = displayLocalRect(selection: CGRect(x: -1820, y: 980, width: 300, height: 50),
                                 screenFrame: CGRect(x: -1920, y: 0, width: 1920, height: 1080))
        XCTAssertEqual(r, CGRect(x: 100, y: 50, width: 300, height: 50))
    }

    func testSelectionIsClippedToTheScreen() {
        let r = displayLocalRect(selection: CGRect(x: 1400, y: -20, width: 100, height: 60),
                                 screenFrame: CGRect(x: 0, y: 0, width: 1440, height: 900))
        XCTAssertEqual(r, CGRect(x: 1400, y: 860, width: 40, height: 40))
    }

    func testSelectionOffScreenIsEmpty() {
        let r = displayLocalRect(selection: CGRect(x: 5000, y: 5000, width: 10, height: 10),
                                 screenFrame: CGRect(x: 0, y: 0, width: 1440, height: 900))
        XCTAssertEqual(r, .zero)
    }
}
