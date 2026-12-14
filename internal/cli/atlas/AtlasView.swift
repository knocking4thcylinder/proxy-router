import SwiftUI
import AppKit

extension Color {
    init(rgb: Int) {
        self.init(red: Double(rgb >> 16)/255, green: Double((rgb >> 8) & 255)/255,
                  blue: Double(rgb & 255)/255)
    }
    static let relay = Color(rgb: 0xaba5ff)
    static let muted = Color(rgb: 0xacacbc)
    static let ink = Color(rgb: 0xf4f4fa)
    static let danger = Color(rgb: 0xff939e)
}

struct Row: ButtonStyle {
    var selected = false
    func makeBody(configuration: Configuration) -> some View {
        Surface(control: configuration, selected: selected)
    }

    struct Surface: View {
        let control: ButtonStyleConfiguration
        let selected: Bool
        @State var hover = false
        var body: some View {
            control.label.padding(.horizontal, 8).frame(maxWidth: .infinity, minHeight: 43, alignment: .leading)
                .contentShape(Rectangle())
                .background(selected ? Color(rgb: 0x302e45) : Color.white.opacity(hover ? 0.065 : 0),
                            in: RoundedRectangle(cornerRadius: 9))
                .opacity(control.isPressed ? 0.65 : 1)
                .onHover { hover = $0 }
        }
    }
}

struct AtlasView: View {
    @ObservedObject var model: PanelModel
    let resize: (CGFloat) -> Void
    let dismiss: () -> Void
    @FocusState var searching: Bool
    @State var copied = ""

    var body: some View {
        VStack(spacing: 0) {
            if let state = model.snapshot {
                if model.page == .home { home(state) }
                else {
                    VStack(spacing: 5) {
                        header
                        content(state)
                    }.padding(13)
                }
                let problem = model.error.isEmpty ? state.Problem : model.error
                if !problem.isEmpty {
                    Text(problem).font(.caption).foregroundStyle(Color.danger).lineLimit(4)
                        .padding(10).help(problem)
                }
            } else if !model.error.isEmpty {
                Text(model.error).padding()
            } else {
                ProgressView().controlSize(.small).padding(36)
            }
        }
        .frame(width: 340).fixedSize(horizontal: false, vertical: true)
        .background(Color(rgb: 0x1c1d23))
        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 20).strokeBorder(.white.opacity(0.095)))
        .foregroundStyle(Color.ink).font(.system(size: 14))
        .preferredColorScheme(.dark).tint(.relay).buttonStyle(.plain)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
            if height > 0 { resize(height) }
        }
        .onExitCommand { if model.page == .home { dismiss() } else { model.back() } }
        .onChange(of: model.page) { _ in searching = model.page == .servers || model.page == .add || model.page == .route }
    }

    @ViewBuilder func content(_ state: Snapshot) -> some View {
        switch model.page {
        case .home: EmptyView()
        case .add: add(state)
        case .servers, .route: picker(state)
        case .delete: confirm
        case .mode: modes(state)
        case .settings: settings(state)
        case .files: files
        case .domains:
            ScrollView {
                Text((model.domains[model.editing?.Key ?? ""] ?? []).joined(separator: "\n"))
                    .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }.frame(height: 285)
        }
    }

    var title: String {
        switch model.page {
        case .home: return ""
        case .servers: return "Default server"
        case .route, .delete: return model.editing?.Title ?? "Choose a route"
        case .settings: return "Settings"
        case .mode: return "Traffic mode"
        case .add: return "Add rule"
        case .files: return "Files and logs"
        case .domains: return "Service domains"
        }
    }

    var header: some View {
        HStack {
            Button { model.back() } label: { Image(systemName: "chevron.left").frame(width: 30, height: 32) }
                .accessibilityLabel("Back")
            Text(title).font(.system(size: 18, weight: .semibold)).lineLimit(1).help(title)
            Spacer()
            if model.page == .route, let r = model.editing, model.domains[r.Key] != nil {
                Button("Domains") { model.show(.domains) }.foregroundStyle(Color.relay).font(.caption)
            }
        }
    }

    func home(_ s: Snapshot) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: 15) {
                power(s)
                VStack(alignment: .leading, spacing: 4) {
                    Button { model.show(.servers) } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            Text("Default server").foregroundStyle(Color.muted).font(.system(size: 12))
                            HStack(spacing: 5) {
                                if let current = s.find(s.Current) {
                                    flag(current)
                                    Text(current.Label).lineLimit(1).truncationMode(.middle)
                                } else { Text("Choose server") }
                                Image(systemName: "chevron.down").font(.caption2).foregroundStyle(Color.relay)
                            }.font(.system(size: 17, weight: .semibold))
                        }.contentShape(Rectangle())
                    }.help(s.Current.Name)
                    Text(s.Note).font(.system(size: 12)).foregroundStyle(Color.muted)
                        .lineLimit(2).help(s.Note)
                }
                Spacer(minLength: 0)
                Button { model.show(.settings) } label: {
                    Image(systemName: "gearshape").font(.system(size: 18)).frame(width: 32, height: 32)
                        .background(Color.black.opacity(0.24), in: Circle())
                }.offset(y: -29).accessibilityLabel("Settings")
            }
            .padding(.leading, 19).padding(.trailing, 9).frame(height: 112)
            .background(alignment: .trailing) {
                AtlasMap(server: s.find(model.preview ?? s.Current))
                    .opacity(s.Icon == "on" ? 0.92 : 0.23)
            }
            .background(LinearGradient(colors: [Color(rgb: 0x22222c), Color(rgb: 0x272644)],
                                       startPoint: .leading, endPoint: .trailing))
            Divider()
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(s.Rules, id: \.Key) { rule in
                        Button { model.edit(rule) } label: {
                            HStack(spacing: 8) {
                                symbol(rule.Kind, rule.Title, rule.Value)
                                Text(rule.Title).lineLimit(1).help(rule.Value)
                                line(rule).frame(minWidth: 9)
                                ViewThatFits(in: .horizontal) {
                                    destination(rule, s).fixedSize()
                                    destination(rule, s).frame(width: 132, alignment: .trailing)
                                }.layoutPriority(1)
                            }.opacity(s.Icon == "on" && s.Tun ? 1 : 0.62)
                        }.buttonStyle(Row()).onHover { over in
                            model.preview = over && !rule.Direct && !rule.Blocked ? rule.target : nil
                        }
                    }
                }
            }.frame(height: CGFloat(min(5, s.Rules.count)) * 43).padding(.horizontal, 13).padding(.top, 7)
            Button { model.category = "Services"; model.show(.add) } label: {
                Label("Add rule", systemImage: "plus").foregroundStyle(Color.relay)
            }.buttonStyle(Row()).padding(.horizontal, 13).disabled(s.Revision.isEmpty)
        }.padding(.bottom, 6)
    }

    func power(_ s: Snapshot) -> some View {
        let on = s.Icon == "on"
        return Button { model.change("power") } label: {
            ZStack {
                RoundedRectangle(cornerRadius: 23, style: .continuous)
                    .fill(LinearGradient(colors: on ? [Color(rgb: 0xc7c3ff), .relay, Color(rgb: 0x9d97f6)] :
                                            [Color(rgb: 0x181920)], startPoint: .topLeading, endPoint: .bottomTrailing))
                    .shadow(color: .black.opacity(0.5), radius: 2, y: 2)
                if s.Icon == "waiting" { ProgressView().controlSize(.small) }
                else if let image = model.images[on ? "on" : "off"] {
                    Image(nsImage: image).renderingMode(.template).resizable().frame(width: 48, height: 48)
                        .foregroundStyle(on ? Color(rgb: 0x1c1a26) : Color.muted)
                }
            }.frame(width: 76, height: 76)
        }.disabled(s.Busy || s.Foreground || model.pending)
            .accessibilityLabel(s.Connected ? "Turn off" : "Turn on").help(s.Status)
    }

    func line(_ rule: Rule) -> some View {
        Canvas { context, size in
            var path = Path()
            path.move(to: CGPoint(x: 0, y: 3))
            path.addLine(to: CGPoint(x: size.width-3, y: 3))
            context.stroke(path, with: .color(rule.Blocked ? .danger : Color(rgb: 0x504e63)),
                           style: StrokeStyle(lineWidth: 1, dash: rule.Direct ? [3,3] : []))
            let end = Path(ellipseIn: CGRect(x: size.width-6, y: 0.5, width: 5, height: 5))
            if rule.Direct { context.stroke(end, with: .color(.muted)) }
            else { context.fill(end, with: .color(rule.Blocked ? .danger : .relay)) }
        }.frame(height: 6)
    }

    @ViewBuilder func destination(_ rule: Rule, _ s: Snapshot) -> some View {
        HStack(spacing: 5) {
            if rule.Direct { Image(systemName: "arrow.right.to.line"); Text("Direct") }
            else if rule.Blocked { Label("Blocked", systemImage: "exclamationmark.circle").foregroundStyle(Color.danger) }
            else if let server = s.find(rule.target) { flag(server); Text(server.Label) }
            else { Text(rule.Server) }
        }.font(.system(size: 13)).lineLimit(1).truncationMode(.middle).help(rule.Direct ? "Direct" : rule.Group + " / " + rule.Server)
    }

    @ViewBuilder func flag(_ server: Server) -> some View {
        if server.Flag.isEmpty { Image(systemName: "globe").foregroundStyle(Color.relay) }
        else { Text(server.Flag) }
    }

    @ViewBuilder func symbol(_ kind: String, _ name: String, _ path: String) -> some View {
        Group {
            if kind == "Apps" && path.hasPrefix("/") {
                Image(nsImage: NSWorkspace.shared.icon(forFile: path)).resizable()
            } else if kind == "Services", let image = model.images["app-" + name.lowercased()] {
                Image(nsImage: image).resizable()
            } else {
                Image(systemName: kind == "CLI" ? "terminal" : kind == "IP" ? "number" : "globe")
                    .foregroundStyle(Color.muted)
            }
        }.frame(width: 19, height: 19)
    }
}
