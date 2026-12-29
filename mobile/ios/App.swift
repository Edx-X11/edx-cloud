import UIKit
import WebKit

// The drive's own page, with iOS's share sheet joined on for downloads. The drive runs inside the app: iOS puts it to
// sleep a little after the app leaves the screen, so other devices reach an iPhone while the app is open.

@main
final class AppDelegate: UIResponder, UIApplicationDelegate {
    var window: UIWindow?

    func application(_ app: UIApplication, didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        let w = UIWindow(frame: UIScreen.main.bounds)
        w.backgroundColor = Page.night
        w.rootViewController = Page()
        w.makeKeyAndVisible()
        window = w
        return true
    }

    func application(_ app: UIApplication, open url: URL, options: [UIApplication.OpenURLOptionsKey: Any] = [:]) -> Bool {
        (window?.rootViewController as? Page)?.take(url)
        return true
    }
}

final class Page: UIViewController, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate {
    static let night = UIColor(red: 0x16 / 255, green: 0x0c / 255, blue: 0x12 / 255, alpha: 1)
    private let web: WKWebView = {
        let c = WKWebViewConfiguration()
        c.allowsInlineMediaPlayback = true
        return WKWebView(frame: .zero, configuration: c)
    }()
    private let wait = UILabel()
    private var home: String?
    private var saved: [ObjectIdentifier: URL] = [:]
    private var starting = false

    override var preferredStatusBarStyle: UIStatusBarStyle { .lightContent }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = Page.night
        web.navigationDelegate = self
        web.uiDelegate = self
        web.isOpaque = false
        web.backgroundColor = Page.night
        web.scrollView.backgroundColor = Page.night
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.allowsBackForwardNavigationGestures = true
        web.isHidden = true
        wait.text = "Starting EDX Drive…"
        wait.textColor = UIColor(red: 0xf1 / 255, green: 0xdf / 255, blue: 0xe3 / 255, alpha: 1)
        wait.numberOfLines = 0
        wait.textAlignment = .center
        for v in [web, wait] as [UIView] {
            v.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(v)
        }
        NSLayoutConstraint.activate([
            web.topAnchor.constraint(equalTo: view.topAnchor), web.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            web.leadingAnchor.constraint(equalTo: view.leadingAnchor), web.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            wait.centerYAnchor.constraint(equalTo: view.centerYAnchor), wait.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 28),
            wait.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -28),
        ])
        NotificationCenter.default.addObserver(self, selector: #selector(woke), name: UIApplication.didBecomeActiveNotification, object: nil)
        start()
    }

    static var files: URL { FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0] }

    private func start() {
        if starting { return }
        starting = true
        let data = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("EDX Drive")
        let device = UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone"
        DispatchQueue.global().async {
            var said = "!it gave no answer"
            if let c = EDXDriveStart(data.path, Page.files.path, device) {
                said = String(cString: c)
                free(c)
            }
            DispatchQueue.main.async {
                self.starting = false
                if said.hasPrefix("!") {
                    self.wait.text = "EDX Drive couldn't start: " + said.dropFirst()
                    return
                }
                guard let u = URL(string: said), let host = u.host, let port = u.port else { return }
                self.home = "http://\(host):\(port)"
                self.web.load(URLRequest(url: u))
            }
        }
    }

    /// iOS may have closed the drive's connections while the app was asleep.
    @objc private func woke() {
        guard let home, let u = URL(string: home + "/api/hello") else { return }
        URLSession.shared.dataTask(with: URLRequest(url: u, timeoutInterval: 3)) { _, r, _ in
            if (r as? HTTPURLResponse)?.statusCode != 200 { DispatchQueue.main.async { self.start() } }
        }.resume()
    }

    /// A file opened with EDX Drive from another app is copied in.
    func take(_ url: URL) {
        let open = url.startAccessingSecurityScopedResource()
        defer { if open { url.stopAccessingSecurityScopedResource() } }
        let dir = Page.files.appendingPathComponent("From other apps")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let stem = url.deletingPathExtension().lastPathComponent, ext = url.pathExtension
        var to = dir.appendingPathComponent(url.lastPathComponent), n = 2
        while FileManager.default.fileExists(atPath: to.path) {
            to = dir.appendingPathComponent("\(stem) (\(n))" + (ext.isEmpty ? "" : "." + ext))
            n += 1
        }
        var said = "Added. Look in “From other apps”."
        do { try FileManager.default.copyItem(at: url, to: to) } catch { said = "That couldn't be added: \(error.localizedDescription)" }
        tell(said)
    }

    private func tell(_ s: String) {
        let a = UIAlertController(title: nil, message: s, preferredStyle: .alert)
        a.addAction(UIAlertAction(title: "OK", style: .default))
        present(a, animated: true)
    }

    func webView(_ v: WKWebView, didFinish n: WKNavigation!) {
        web.isHidden = false
        wait.isHidden = true
    }

    func webView(_ v: WKWebView, decidePolicyFor a: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let u = a.request.url else { return decisionHandler(.cancel) }
        if let home, u.absoluteString.hasPrefix(home) || u.scheme == "about" || u.scheme == "blob" {
            return decisionHandler(a.shouldPerformDownload ? .download : .allow)
        }
        decisionHandler(.cancel)
        if u.scheme == "https" || u.scheme == "http" { UIApplication.shared.open(u) }
    }

    func webView(_ v: WKWebView, decidePolicyFor r: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        let how = (r.response as? HTTPURLResponse)?.value(forHTTPHeaderField: "Content-Disposition") ?? ""
        decisionHandler(how.hasPrefix("attachment") || !r.canShowMIMEType ? .download : .allow)
    }

    func webView(_ v: WKWebView, createWebViewWith c: WKWebViewConfiguration, for a: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if let u = a.request.url { UIApplication.shared.open(u) }
        return nil
    }

    // the page asks this before throwing away changes to a file
    func webView(_ v: WKWebView, runJavaScriptConfirmPanelWithMessage m: String, initiatedByFrame f: WKFrameInfo, completionHandler done: @escaping (Bool) -> Void) {
        let a = UIAlertController(title: nil, message: m, preferredStyle: .alert)
        a.addAction(UIAlertAction(title: "Cancel", style: .cancel) { _ in done(false) })
        a.addAction(UIAlertAction(title: "OK", style: .default) { _ in done(true) })
        present(a, animated: true)
    }

    func webView(_ v: WKWebView, navigationAction a: WKNavigationAction, didBecome d: WKDownload) { d.delegate = self }
    func webView(_ v: WKWebView, navigationResponse r: WKNavigationResponse, didBecome d: WKDownload) { d.delegate = self }

    func download(_ d: WKDownload, decideDestinationUsing r: URLResponse, suggestedFilename name: String, completionHandler: @escaping (URL?) -> Void) {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let to = dir.appendingPathComponent((name as NSString).lastPathComponent)
        saved[ObjectIdentifier(d)] = to
        completionHandler(to)
    }

    func downloadDidFinish(_ d: WKDownload) {
        guard let u = saved.removeValue(forKey: ObjectIdentifier(d)) else { return }
        let s = UIActivityViewController(activityItems: [u], applicationActivities: nil)
        s.popoverPresentationController?.sourceView = view
        s.popoverPresentationController?.sourceRect = CGRect(x: view.bounds.midX, y: view.bounds.midY, width: 1, height: 1)
        s.completionWithItemsHandler = { _, _, _, _ in try? FileManager.default.removeItem(at: u.deletingLastPathComponent()) }
        present(s, animated: true)
    }

    func download(_ d: WKDownload, didFailWithError e: Error, resumeData: Data?) {
        saved.removeValue(forKey: ObjectIdentifier(d))
        tell("That couldn't be saved: \(e.localizedDescription)")
    }
}
