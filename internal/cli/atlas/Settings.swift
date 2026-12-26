import AppKit
import SwiftUI

extension AtlasView {
    func option(_ title: String, _ icon: String, _ detail: String = "", action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Image(systemName: icon).frame(width: 19).foregroundStyle(Color.muted)
                Text(title).fixedSize()
                Spacer()
                Text(detail).font(.callout).foregroundStyle(Color.muted).lineLimit(2)
                    .multilineTextAlignment(.trailing).truncationMode(.middle).help(detail)
                Image(systemName: "chevron.right").font(.caption).foregroundStyle(Color.muted)
            }
        }.buttonStyle(Row())
    }

    func settingSwitch(_ name: String, _ symbol: String, _ action: String, _ value: Bool,
                       hint: String? = nil) -> some View {
        HStack(spacing: 8) {
            Image(systemName: symbol).frame(width: 19).foregroundStyle(Color.muted)
            VStack(alignment: .leading, spacing: 3) {
                Text(name)
                if let hint {
                    Text(hint).font(.caption).foregroundStyle(Color.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 4)
            Toggle(name, isOn: Binding(get: { value }, set: { model.change(action, ["Enabled": $0]) }))
                .labelsHidden().toggleStyle(.switch).controlSize(.small)
        }
        .padding(.horizontal, 8).padding(.vertical, 6)
        .frame(maxWidth: .infinity, minHeight: 43, alignment: .leading)
    }

    func settings(_ s: Snapshot) -> some View {
        VStack(spacing: 0) {
            option("Traffic mode", "globe", s.Tun ? "All traffic" : "Proxy only") { model.show(.mode) }.disabled(s.Busy || s.Foreground)
            Divider().padding(.vertical, 6)
            settingSwitch("Start tray at login", "power", "login", s.Login)
            option("Files and logs", "folder") { model.show(.files) }
            if s.Outdated && !s.Foreground {
                option("Update service", "arrow.clockwise", "Next start") { model.change("restart") }.disabled(s.Busy)
            }
            if let latest = model.update, !latest.isEmpty {
                option("Install update", "arrow.down.circle", latest) { confirmUpdate = true }
                    .disabled(s.Busy || model.pending)
                    .confirmationDialog("Install " + latest + "?", isPresented: $confirmUpdate, titleVisibility: .visible) {
                        Button("Install update") { model.change("update") }
                        Button("Cancel", role: .cancel) {}
                    } message: { Text("The tray will reopen. Routing continues with the current version until the service starts again.") }
            } else {
                option(model.update == nil ? "Check for updates" : "Up to date", "arrow.clockwise") {
                    model.checkUpdate()
                }.disabled(s.Busy || model.pending)
            }
            Divider().padding(.vertical, 6)
            settingSwitch("Experimental", "bolt", "experimental", s.Experimental)
                .disabled(s.Busy)
            if s.Experimental {
                settingSwitch("Auto-switch", "arrow.left.arrow.right", "auto", s.Auto,
                              hint: "Switch if the server stalls.")
                    .disabled(s.Current.Name.isEmpty || s.Busy)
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
            settingsFooter(s)
        }
    }

    @ViewBuilder func settingsFooter(_ s: Snapshot) -> some View {
        Divider().padding(.vertical, 6)
        if model.pending || s.Busy {
            HStack(spacing: 8) {
                ProgressView().controlSize(.mini).frame(width: 19)
                Text(s.Busy ? s.Status : (model.checkingUpdate ? "Checking for updates…" : "Working…"))
                    .font(.caption).foregroundStyle(Color.muted)
                Spacer()
            }.padding(.horizontal, 8).frame(height: 43)
        } else {
            Button(action: model.quitTray) {
                HStack(spacing: 8) {
                    Image(systemName: "rectangle.portrait.and.arrow.right").frame(width: 19).foregroundStyle(Color.muted)
                    VStack(alignment: .leading, spacing: 3) {
                        Text("Quit tray")
                        Text("Leaves the service running").font(.caption).foregroundStyle(Color.muted)
                    }
                    Spacer()
                    Text("⌘Q").foregroundStyle(Color.muted)
                }
            }.buttonStyle(Row())
        }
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
                    .accessibilityAddTraits(tun == s.Tun ? .isSelected : [])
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
