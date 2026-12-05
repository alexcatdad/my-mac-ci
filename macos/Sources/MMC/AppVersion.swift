import Foundation

/// The running app's version. Release builds carry the CalVer release in
/// `ReleaseVersion`; a development bundle has none and reads "dev".
enum AppVersion {
    static var current: String { display(info: Bundle.main.infoDictionary) }

    static func display(info: [String: Any]?) -> String {
        if let release = info?["ReleaseVersion"] as? String, !release.isEmpty { return release }
        return "dev"
    }

    /// "2026.12.05.0", or "2026.12.05.0 · helper dev" when the helper differs.
    static func summary(app: String, helper: String?) -> String {
        guard let helper, !helper.isEmpty, helper != app else { return app }
        return "\(app) · helper \(helper)"
    }
}
