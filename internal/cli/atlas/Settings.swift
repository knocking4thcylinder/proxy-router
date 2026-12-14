import AppKit
import SwiftUI

extension AtlasView {
    func option(_ title: String, _ icon: String, _ detail: String = "", action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Label(title, systemImage: icon)
                Spacer()
                Text(detail).font(.callout).foregroundStyle(Color.muted).lineLimit(1)
                Image(systemName: "chevron.right").font(.caption).foregroundStyle(Color.muted)
            }
        }.buttonStyle(Row())
    }

    func settings(_ s: Snapshot) -> some View {
        VStack(spacing: 0) {
            option("Traffic mode", "globe", s.Tun ? "All traffic" : "Proxy only") { model.show(.mode) }
            Toggle(isOn: Binding(get: { s.Auto }, set: { model.change("auto", ["Enabled": $0]) })) {
                VStack(alignment: .leading) {
                    Label("Auto-switch", systemImage: "arrow.left.arrow.right")
                    Text("Switch servers if the current one stalls.").font(.caption).foregroundStyle(Color.muted)
                }
            }.padding(8).disabled(s.Current.Name.isEmpty)
            Divider().padding(.vertical, 6)
            Toggle(isOn: Binding(get: { s.Login }, set: { model.change("login", ["Enabled": $0]) })) {
                Label("Start tray at login", systemImage: "power")
            }.padding(8)
            option("Files and logs", "folder") { model.show(.files) }
            if s.Outdated && !s.Foreground {
                option("Update service", "arrow.clockwise", "Restart") { model.change("restart") }
            }
            if let latest = model.update, !latest.isEmpty {
                option("Install update", "arrow.down.circle", latest) { model.change("update") }
            } else {
                option(model.update == nil ? "Check for updates" : "Up to date", "arrow.clockwise") {
                    model.checkUpdate()
                }
            }
            if !s.Addresses.isEmpty {
                Divider().padding(.vertical, 8)
                Text("Local proxies").font(.callout).foregroundStyle(Color.muted)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.leading, 8)
                ForEach(s.Addresses.keys.sorted(), id: \.self) { name in
                    let value = s.Addresses[name] ?? ""
                    Button {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(value, forType: .string)
                        copied = name
                        DispatchQueue.main.asyncAfter(deadline: .now()+1.5) { copied = "" }
                    } label: {
                        HStack { Text(name); Spacer(); Text(value).monospacedDigit()
                            Image(systemName: copied == name ? "checkmark" : "doc.on.doc")
                        }
                    }.buttonStyle(Row()).help("Copy address")
                }
            }
            if model.pending || s.Busy {
                Text(s.Busy ? s.Status : "Working…").foregroundStyle(Color.muted)
            }
        }.toggleStyle(.switch).controlSize(.small).disabled(model.pending || s.Busy)
    }

    func modes(_ s: Snapshot) -> some View {
        VStack {
            ForEach([true, false], id: \.self) { tun in
                Button { model.change("mode", ["Enabled": tun], to: .settings) } label: {
                    HStack {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(tun ? "All traffic" : "Proxy only").fontWeight(.semibold)
                            Text(tun ? "Use the tunnel for all apps. Rules take priority over the default server." :
                                 "Only apps configured to use the local proxy are routed. App rules pause.")
                                .foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
                        }
                        Spacer()
                        if tun == s.Tun { Image(systemName: "checkmark").foregroundStyle(Color.relay) }
                    }.padding(8)
                }.buttonStyle(Row(selected: tun == s.Tun))
            }
        }.disabled(s.Foreground || s.Busy || model.pending)
    }

    var files: some View {
        VStack(spacing: 0) {
            option("Routing rules", "list.bullet", "Domain and IP") { model.change("rules") }
            option("Config file", "doc", "config.yaml") { model.change("config") }
            option("Service log", "doc.text", "proxy-router.log") { model.change("log") }
            option("Config folder", "folder") { model.change("folder") }
        }
    }
}
