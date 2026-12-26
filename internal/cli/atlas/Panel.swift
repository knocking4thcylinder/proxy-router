import AppKit
import SwiftUI

struct Target: Decodable, Hashable {
    let Group, Name: String
}

struct Server: Decodable {
    let Group, Name, Label, Flag, Country, Latency: String
    let Saved: Bool
    let Recent: Int
    var target: Target { Target(Group: Group, Name: Name) }
}

struct Rule: Decodable {
    let Key, Title, Kind, Value, Group, Server: String
    let Direct, Blocked: Bool
    let Alias, Section: String
    var displayName: String { Alias.isEmpty ? Title : Alias }
    var target: Target { Target(Group: Group, Name: Server) }
}

// Snapshots carry display fields only.
struct Subscription: Decodable {
    let Name, Updated, Usage, Expires, Warning: String
    let Servers: Int
    let Failed, Limited: Bool
    let Fraction: Double
    var serverCount: String { Servers == 1 ? "1 server" : "\(Servers) servers" }
}

struct Snapshot: Decodable {
    let Default: String
    let Status, Icon, Note, Problem, Revision: String
    let Connected, Foreground, Tun, Busy, Auto, Experimental, Login, Outdated: Bool
    let Current: Target
    let Rules: [Rule]
    let Servers: [Server]
    let Subscriptions: [Subscription]
    let Addresses: [String: String]
    func find(_ id: Target) -> Server? { Servers.first { $0.target == id } }
}

struct Program: Decodable {
    let Name, Process: String
}

enum Page {
    case home, servers, add, editor, match, route, delete, settings, files, domains
    case group, groupRoute, confirmGroup, ungroup
    case subs, subAdd, subRemove
}

enum SubscriptionWork: Equatable {
    case idle
    case one(String)
    case all
}

struct RuleSection: Identifiable {
    let id: String
    let rules: [Rule]
    static func sections(_ rules: [Rule]) -> [RuleSection] {
        let groups = Dictionary(grouping: rules, by: \.Section)
        return groups.keys.sorted { a, b in
            if a.isEmpty || b.isEmpty { return !a.isEmpty }
            return a.localizedStandardCompare(b) == .orderedAscending
        }.map { RuleSection(id: $0, rules: groups[$0] ?? []) }
    }
}

final class PanelModel: ObservableObject {
    @Published var snapshot: Snapshot?
    @Published var page = Page.home
    @Published var error = ""
    @Published var pending = false
    @Published var checkingUpdate = false
    private var refreshError: String?
    @Published var images = [String: NSImage]()
    @Published var domains = [String: [String]]()
    @Published var programs = [String: [Program]]()
    @Published var update: String?
    @Published var query = ""
    @Published var category = "Services"
    @Published var scope = "All"
    @Published var preview: Target?
    @Published var alias = ""
    @Published var section = ""
    @Published var collapsed = Set<String>()
    @Published var destination: Target?
    @Published var direct = false
    @Published var subURL = ""
    @Published var subName = ""
    @Published var subTarget = ""
    @Published var subWork = SubscriptionWork.idle
    @Published var notice = ""
    var originalKey = ""
    var originalSection = ""
    var editing: Rule?
    var revision = ""
    var adding = false
    var draftKind = ""
    private let worker = DispatchQueue(label: "proxy-router.panel")
    private var refreshing = false
    private var generation = 0

    // AppKit and published properties stay on main. The serial queue also
    // prevents a periodic read from overtaking a mutation.
    private func request<T: Decodable>(_ action: String, _ args: [String: Any] = [:],
                                       then: @escaping (T) -> Void) {
        worker.async {
            do {
                var fields = args
                fields["Action"] = action
                let input = try JSONSerialization.data(withJSONObject: fields)
                let ptr = String(decoding: input, as: UTF8.self).withCString { atlas_request($0) }!
                defer { free(ptr) }
                let data = Data(bytes: ptr, count: strlen(ptr))
                let decoder = JSONDecoder()
                if let failure = try? decoder.decode(Failure.self, from: data) {
                    DispatchQueue.main.async { self.failed(failure.Error, action: action) }
                    return
                }
                let result = try decoder.decode(T.self, from: data)
                DispatchQueue.main.async { then(result) }
            } catch {
                DispatchQueue.main.async { self.failed(error.localizedDescription, action: action) }
            }
        }
    }

    private struct Failure: Decodable { let Error: String }
    private func failed(_ message: String, action: String) {
        error = message
        if action == "state" {
            refreshing = false
            refreshError = message
        } else if !["catalog", "apps", "commands", "resources", "validate"].contains(action) {
            pending = false
            checkingUpdate = false
            subWork = .idle
            if action == "subUpdate" || action == "subUpdateAll" { refresh() }
        }
    }

    func start() {
        request("resources") { (assets: [String: Data]) in
            self.images = assets.compactMapValues { NSImage(data: $0) }
        }
        refresh()
    }

    func refresh() {
        guard !refreshing else { return }
        refreshing = true
        request("state") { (state: Snapshot) in
            if let previous = self.refreshError, self.error == previous { self.error = "" }
            self.refreshError = nil
            self.snapshot = state
            self.refreshing = false
        }
    }

    func show(_ next: Page) {
        generation += 1
        query = ""
        scope = "All"
        preview = nil
        error = ""
        notice = ""
        if page == .subAdd {
            subURL = ""
            subName = ""
        }
        page = next
        if next == .add || next == .match { loadCategory() }
    }

    func back() {
        switch page {
        case .editor: show(adding ? .add : .home)
        case .route, .delete, .domains, .match: show(.editor)
        case .groupRoute, .ungroup: show(.group)
        case .confirmGroup: show(.groupRoute)
        case .files, .subs: show(.settings)
        case .subAdd, .subRemove: show(.subs)
        default: show(.home)
        }
    }

    func loadCategory() {
        query = ""
        let kind = category
        if kind == "Services" {
            request("catalog") { (values: [String: [String]]) in self.domains = values }
        } else if kind == "Apps" || kind == "CLI" {
            request(kind == "Apps" ? "apps" : "commands") { (items: [Program]) in
                self.programs[kind] = items.sorted {
                    $0.Name.localizedStandardCompare($1.Name) == .orderedAscending
                }
            }
        }
    }

    func edit(_ rule: Rule, new: Bool = false, kind: String = "") {
        originalKey = new ? "" : rule.Key
        alias = rule.Alias
        section = rule.Section
        direct = rule.Direct
        destination = rule.Server.isEmpty ? nil : rule.target
        adding = new
        revision = snapshot?.Revision ?? ""
        setMatch(rule, kind: kind)
    }

    private func setMatch(_ rule: Rule, kind: String) {
        editing = rule
        draftKind = kind
        if domains.isEmpty && rule.Kind == "Services" {
            request("catalog") { (values: [String: [String]]) in self.domains = values }
        }
        show(.editor)
    }

    func draft(_ kind: String, _ value: String) {
        let token = generation
        request("validate", ["Kind": kind, "Value": value]) { (rule: Rule) in
            guard self.generation == token else { return }
            if self.page == .match {
                if rule.Key != self.originalKey && self.snapshot?.Rules.contains(where: { $0.Key == rule.Key }) == true {
                    self.error = "This match already has a rule."
                    return
                }
                self.setMatch(rule, kind: kind)
            } else if let old = self.snapshot?.Rules.first(where: { $0.Key == rule.Key }) {
                self.edit(old)
            } else {
                self.edit(rule, new: true, kind: kind)
            }
        }
    }

    func change(_ action: String, _ args: [String: Any] = [:], to next: Page? = nil,
                success: String = "") {
        guard !pending else { return }
        pending = true
        error = ""
        notice = ""
        let token = generation
        request(action, args) { (_: String?) in
            self.pending = false
            self.subWork = .idle
            if action == "save", let group = args["Section"] as? String {
                self.collapsed.remove(group.trimmingCharacters(in: .whitespacesAndNewlines))
            }
            if self.generation == token {
                if let next { self.show(next) }
                self.notice = success
            }
            self.refresh()
        }
    }

    func selectDestination(_ target: Target?) {
        destination = target
        direct = target == nil
        show(page == .groupRoute ? .confirmGroup : .editor)
    }

    func saveRule(delete: Bool = false) {
        guard let r = editing else { return }
        change(delete ? "delete" : "save",
               ["Key": originalKey, "Kind": draftKind, "Value": r.Value,
                "Alias": alias, "Section": section, "Revision": revision, "Direct": direct,
                "Group": destination?.Group ?? "", "Name": destination?.Name ?? ""], to: .home)
    }

    func editGroup(_ name: String) {
        revision = snapshot?.Revision ?? ""
        originalSection = name
        section = name
        direct = false
        destination = nil
        show(.group)
    }

    func saveGroup(target: Bool = false, remove: Bool = false) {
        change(target ? "sectionTarget" : "section",
               ["PreviousSection": originalSection, "Section": remove ? "" : section,
                "Revision": revision, "Direct": direct,
                "Group": destination?.Group ?? "", "Name": destination?.Name ?? ""], to: .home)
    }

    func quitTray() {
        guard !pending, snapshot?.Busy != true else { return }
        pending = true
        request("quitTray") { (_: String?) in
            // Standalone panels have no tray to send the usual quit command.
            controller?.stop()
        }
    }

    func checkUpdate() {
        guard !pending else { return }
        pending = true
        checkingUpdate = true
        error = ""
        request("check") { (latest: String) in
            self.checkingUpdate = false
            self.pending = false
            self.update = latest
        }
    }

    func addSubscription() {
        guard !pending else { return }
        let url = subURL.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = subName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let link = URL(string: url), link.scheme?.lowercased() == "https",
              link.host?.isEmpty == false else {
            error = "Enter a valid HTTPS link."
            return
        }
        change("subAdd", ["Value": url, "Name": name], to: .subs, success: "Subscription added")
    }

    func updateSubscription(_ name: String? = nil) {
        guard !pending else { return }
        if let name {
            subWork = .one(name)
            change("subUpdate", ["Name": name], success: name + " updated")
        } else {
            subWork = .all
            change("subUpdateAll", success: "Subscriptions updated")
        }
    }

    func removeSubscription(_ name: String) {
        change("subRemove", ["Name": name], to: .subs, success: name + " removed")
    }
}

private final class TrayWindow: NSPanel {
    override var canBecomeKey: Bool { true }
}

private final class Controller: NSObject, NSWindowDelegate {
    let model = PanelModel()
    let window = TrayWindow(contentRect: NSRect(x: 0, y: 0, width: 340, height: 340),
                            styleMask: [.borderless], backing: .buffered, defer: false)
    var anchor: NSPoint?
    var dismissed = Date.distantPast
    var stopping = false
    var idle: Timer?
    var timer: Timer?

    func run(_ point: NSPoint?) {
        window.level = .popUpMenu
        window.isOpaque = false
        window.backgroundColor = .clear
        window.hasShadow = true
        window.isReleasedWhenClosed = false
        window.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        window.delegate = self
        let host = NSHostingView(rootView: AtlasView(model: model, resize: { [weak self] height in
            // Deferring this lets the new page draw clipped to the old frame.
            self?.place(height)
        }, dismiss: { [weak self] in self?.hide() }))
        host.sizingOptions = []
        window.contentView = host
        model.start()
        timer = Timer.scheduledTimer(withTimeInterval: 2, repeats: true) { [weak self] _ in
            if self?.window.isVisible == true { self?.model.refresh() }
        }
        command("show", point)
        NSApp.run()
    }

    func place(_ height: CGFloat) {
        guard let primary = NSScreen.screens.first else { return }
        let top = anchor.map { NSPoint(x: $0.x, y: primary.frame.maxY - $0.y) }
        let visible = NSScreen.screens.first { screen in
            guard let top else { return false }
            return screen.frame.contains(NSPoint(x: top.x + 170, y: top.y - 1))
        }?.visibleFrame ?? (NSScreen.main ?? primary).visibleFrame
        let x = top?.x ?? visible.maxX - 348
        let y = top?.y ?? visible.maxY - 5
        let h = min(ceil(height), visible.height)
        let frame = NSRect(x: max(visible.minX, min(visible.maxX - 340, x)),
                           y: max(visible.minY, min(visible.maxY, y) - h),
                           width: 340, height: h)
        guard window.frame != frame else { return }
        // Let AppKit display the resized host in its normal drawing pass.
        window.setFrame(frame, display: false, animate: false)
    }

    func command(_ action: String, _ point: NSPoint?) {
        if action == "quit" { stop(); return }
        if action == "hide" || (action == "toggle" && window.isVisible) { hide(); return }
        if action == "toggle" && Date().timeIntervalSince(dismissed) < 0.5 {
            dismissed = .distantPast
            return
        }
        idle?.invalidate()
        if let point { anchor = point }
        model.show(.home)
        model.refresh()
        place(window.frame.height)
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
    }

    func windowDidResignKey(_ notification: Notification) {
        if window.isVisible {
            dismissed = Date()
            hide()
        }
    }

    func hide() {
        if model.page == .subAdd { model.show(.home) }
        window.orderOut(nil)
        idle?.invalidate()
        idle = Timer.scheduledTimer(withTimeInterval: 300, repeats: false) { [weak self] _ in
            if self?.model.snapshot?.Busy != true && self?.model.pending != true { self?.stop() }
            else { self?.model.refresh(); self?.hide() }
        }
    }

    @objc func quitTray(_ sender: Any?) {
        guard window.isKeyWindow else { return }
        model.quitTray()
    }

    func stop() {
        guard !stopping else { return }
        stopping = true
        NSApp.stop(nil)
        if let event = NSEvent.otherEvent(with: .applicationDefined, location: .zero,
            modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil,
            subtype: 0, data1: 0, data2: 0) { NSApp.postEvent(event, atStart: true) }
    }
}

private var controller: Controller?

@_cdecl("atlas_run")
public func atlasRun(_ x: Int32, _ y: Int32, _ anchored: Int32) {
    precondition(Thread.isMainThread)
    let app = NSApplication.shared
    app.setActivationPolicy(.accessory)
    let owner = Controller()
    controller = owner
    let menu = NSMenu()
    let application = NSMenu()
    let quit = application.addItem(withTitle: "Quit tray", action: #selector(Controller.quitTray(_:)), keyEquivalent: "q")
    quit.keyEquivalentModifierMask = .command
    quit.target = owner
    menu.addItem(withTitle: "Proxy Router", action: nil, keyEquivalent: "").submenu = application
    let edit = NSMenu()
    for (name, action, key) in [("Cut", "cut:", "x"), ("Copy", "copy:", "c"),
                                ("Paste", "paste:", "v"), ("Select All", "selectAll:", "a")] {
        edit.addItem(withTitle: name, action: NSSelectorFromString(action), keyEquivalent: key)
    }
    menu.addItem(withTitle: "Edit", action: nil, keyEquivalent: "").submenu = edit
    app.mainMenu = menu
    owner.run(anchored == 0 ? nil : NSPoint(x: Int(x), y: Int(y)))
}

@_cdecl("atlas_command")
public func atlasCommand(_ raw: UnsafePointer<CChar>, _ x: Int32, _ y: Int32, _ anchored: Int32) -> Int32 {
    let action = String(cString: raw)
    return DispatchQueue.main.sync {
        guard let controller, !controller.stopping else { return 0 }
        controller.command(action, anchored == 0 ? nil : NSPoint(x: Int(x), y: Int(y)))
        return 1
    }
}
