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
        let subs = s.Subscriptions
        let failed = subs.filter { $0.Failed }.count
        return VStack(spacing: 0) {
            settingSwitch("All traffic", "globe", "mode", s.Tun,
                          hint: s.Tun ? "Use the tunnel for all apps" : "Proxy only · App rules paused")
                .disabled(s.Busy || s.Foreground || model.pending)
            Button { model.show(.subs) } label: {
                HStack(spacing: 8) {
                    Image(systemName: "square.stack.3d.up").frame(width: 19).foregroundStyle(Color.muted)
                    Text("Subscriptions")
                    Spacer(minLength: 4)
                    Text(subs.isEmpty ? "Add" : "\(subs.count)").font(.callout)
                        .foregroundStyle(Color.muted).monospacedDigit()
                    if failed > 0 {
                        Text("· \(failed) failed").font(.callout).foregroundStyle(Color.danger)
                    }
                    Image(systemName: "chevron.right").font(.caption).foregroundStyle(Color.muted)
                }
            }.buttonStyle(Row()).disabled(s.Busy || model.pending)
                .help(subs.isEmpty ? "Add a subscription" : "Manage subscriptions")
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
                checkForUpdates(s)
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

    func checkForUpdates(_ s: Snapshot) -> some View {
        let checked = model.update != nil
        return Button { model.checkUpdate() } label: {
            HStack(spacing: 8) {
                if model.checkingUpdate {
                    ProgressView().controlSize(.mini).frame(width: 19)
                } else {
                    Image(systemName: checked ? "checkmark" : "arrow.clockwise")
                        .frame(width: 19).foregroundStyle(Color.muted)
                }
                Text(checked ? "App is up to date" : "Check for app updates").lineLimit(1)
                Spacer(minLength: 4)
            }
        }.buttonStyle(Row()).disabled(s.Busy || model.pending)
            .help(checked ? "Up to date" : "Check for app updates")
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

    func subscriptions(_ s: Snapshot) -> some View {
        let subs = s.Subscriptions
        return VStack(spacing: 8) {
            if subs.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "link").font(.system(size: 26)).foregroundStyle(Color.relay)
                        .accessibilityHidden(true)
                    Text("No subscriptions").fontWeight(.semibold)
                    Text("Add a subscription to load servers.")
                        .font(.callout).foregroundStyle(Color.muted)
                        .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                }.frame(maxWidth: .infinity).padding(.vertical, 24)
            } else {
                ScrollView {
                    LazyVStack(spacing: 10) {
                        ForEach(subs, id: \.Name) { sub in subscriptionRow(sub) }
                    }.padding(.vertical, 1)
                }.frame(height: subscriptionListHeight(subs))
            }
            commit("Add subscription") { model.show(.subAdd) }
        }.disabled(model.pending || s.Busy)
    }

    func subscriptionRow(_ sub: Subscription) -> some View {
        let updating = model.subWork == .one(sub.Name) || model.subWork == .all
        return VStack(spacing: 6) {
            HStack(spacing: 8) {
                Image(systemName: "link").font(.system(size: 15)).foregroundStyle(Color.relay)
                    .frame(width: 34, height: 34)
                    .background(Color.relay.opacity(0.13), in: RoundedRectangle(cornerRadius: 11, style: .continuous))
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(sub.Name).fontWeight(.semibold).lineLimit(1).truncationMode(.middle)
                        .help(sub.Name)
                    subscriptionStatus(sub, updating: updating)
                }
                Spacer(minLength: 0)
                subscriptionUpdateButton(sub, updating: updating)
                Button {
                    model.subTarget = sub.Name
                    model.show(.subRemove)
                } label: {
                    Image(systemName: "trash").frame(width: 28, height: 34).contentShape(Rectangle())
                }.foregroundStyle(Color.muted).disabled(model.pending)
                    .accessibilityLabel("Remove " + sub.Name).help("Remove " + sub.Name)
            }
            if !sub.Usage.isEmpty || !sub.Expires.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 4) {
                        if !sub.Usage.isEmpty { Text(sub.Usage) }
                        Spacer(minLength: 4)
                        if !sub.Expires.isEmpty { Text("Expires " + sub.Expires) }
                    }.font(.caption).foregroundStyle(Color.muted).lineLimit(1)
                    if sub.Limited {
                        GeometryReader { geo in
                            ZStack(alignment: .leading) {
                                Capsule().fill(Color.white.opacity(0.08))
                                Capsule().fill(Color.relay)
                                    .frame(width: geo.size.width * CGFloat(min(max(sub.Fraction, 0), 1)))
                            }
                        }.frame(height: 4)
                    }
                }
            }
        }
    }

    func subscriptionStatus(_ sub: Subscription, updating: Bool) -> some View {
        HStack(spacing: 4) {
            Text(sub.serverCount)
            if updating {
                Text("·")
                Text("Updating…")
            } else if sub.Failed {
                Text("·")
                Text("Update failed").foregroundStyle(Color.danger)
            } else if !sub.Updated.isEmpty {
                Text("·")
                Text(sub.Updated)
            }
        }.font(.caption).foregroundStyle(Color.muted).lineLimit(1)
    }

    func subscriptionUpdateButton(_ sub: Subscription, updating: Bool) -> some View {
        Button { model.updateSubscription(sub.Name) } label: {
            if updating {
                ProgressView().controlSize(.mini).frame(width: 28, height: 34)
            } else {
                Image(systemName: "arrow.clockwise").frame(width: 28, height: 34).contentShape(Rectangle())
            }
        }.foregroundStyle(Color.muted).disabled(model.pending)
            .accessibilityLabel("Update " + sub.Name).help("Update " + sub.Name)
    }

    // Rows carry a usage line only when the provider reports usage or an
    // expiry, so the scroll area tracks the real content height.
    func subscriptionListHeight(_ subs: [Subscription]) -> CGFloat {
        let rows = subs.reduce(CGFloat.zero) { total, sub in
            total + (sub.Usage.isEmpty && sub.Expires.isEmpty ? 34 : 66)
        }
        return min(rows + CGFloat(max(subs.count - 1, 0)) * 10, 290)
    }

    func newSubscription() -> some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Subscription URL").font(.callout).foregroundStyle(Color.muted)
                SecureField("https://…", text: $model.subURL)
                    .textFieldStyle(.plain).focused($searching)
                    .padding(.horizontal, 10).frame(height: 36)
                    .background(Color(rgb: 0x14151a), in: RoundedRectangle(cornerRadius: 10))
                    .overlay(RoundedRectangle(cornerRadius: 10)
                        .strokeBorder(searching ? Color.relay : Color.white.opacity(0.08)))
                    .accessibilityLabel("Subscription URL")
                    .onSubmit { model.addSubscription() }
            }
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 4) {
                    Text("Name").font(.callout).foregroundStyle(Color.muted)
                    Text("(optional)").font(.caption).foregroundStyle(Color.muted)
                }
                TextField("Use provider name", text: $model.subName)
                    .textFieldStyle(.plain)
                    .padding(.horizontal, 10).frame(height: 36)
                    .background(Color(rgb: 0x14151a), in: RoundedRectangle(cornerRadius: 10))
                    .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.white.opacity(0.08)))
                    .onSubmit { model.addSubscription() }
            }
            Text("Atlas saves the link in your config folder.")
                .font(.caption).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                Button { model.show(.subs) } label: {
                    Text("Cancel").frame(maxWidth: .infinity, minHeight: 38)
                        .background(Color.white.opacity(0.06),
                                    in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
                commit("Add subscription",
                       enabled: !model.subURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
                    model.addSubscription()
                }
            }.disabled(model.pending).padding(.top, 2)
        }.padding(.top, 4).disabled(model.pending || model.snapshot?.Busy == true)
    }

    func removeSubscription(_ s: Snapshot) -> some View {
        let sub = s.Subscriptions.first { $0.Name == model.subTarget }
        return VStack(alignment: .leading, spacing: 12) {
            if let sub {
                HStack(spacing: 10) {
                    Image(systemName: "link").font(.system(size: 18)).foregroundStyle(Color.relay)
                        .frame(width: 36, height: 36)
                        .background(Color.relay.opacity(0.13),
                                    in: RoundedRectangle(cornerRadius: 11, style: .continuous))
                        .accessibilityHidden(true)
                    Text("Remove \(sub.Name)?").font(.system(size: 16, weight: .semibold))
                        .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                }
                Text("This removes \(sub.serverCount) from Atlas. Your plan with the provider stays active.")
                    .font(.callout).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
                if !sub.Warning.isEmpty {
                    Text(sub.Warning).font(.callout).foregroundStyle(Color.danger)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 8) {
                    Button { model.show(.subs) } label: {
                        Text("Cancel").frame(maxWidth: .infinity, minHeight: 38)
                            .background(Color.white.opacity(0.06),
                                        in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                    Button { model.removeSubscription(sub.Name) } label: {
                        Text("Remove").fontWeight(.semibold).frame(maxWidth: .infinity, minHeight: 38)
                            .foregroundStyle(Color(rgb: 0x321319))
                            .background(Color.danger, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                }.disabled(model.pending).padding(.top, 2)
            } else {
                Text("This subscription is no longer available.").foregroundStyle(Color.muted)
                Button("Back to subscriptions") { model.show(.subs) }
                    .foregroundStyle(Color.relay).disabled(model.pending)
            }
        }.padding(.top, 4).disabled(model.pending || s.Busy)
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
