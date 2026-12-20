import SwiftUI
import AppKit

extension AtlasView {
    func search(_ placeholder: String, submit: @escaping () -> Void = {}) -> some View {
        HStack {
            Image(systemName: "magnifyingglass").foregroundStyle(Color.muted)
            TextField(placeholder, text: $model.query).textFieldStyle(.plain)
                .focused($searching).onSubmit(submit)
                .accessibilityLabel(placeholder)
                .task { await Task.yield(); searching = true }
            if !model.query.isEmpty {
                Button { model.query = ""; searching = true } label: { Image(systemName: "xmark.circle.fill") }
                    .accessibilityLabel("Clear search")
            }
        }
        .padding(.horizontal, 10).frame(height: 38)
        .background(Color(rgb: 0x14151a), in: RoundedRectangle(cornerRadius: 11))
        .overlay(RoundedRectangle(cornerRadius: 11).strokeBorder(searching ? Color.relay : Color.white.opacity(0.08)))
    }

    func tabs(_ options: [String], _ selection: Binding<String>) -> some View {
        HStack(spacing: 4) {
            ForEach(options, id: \.self) { value in
                Button { selection.wrappedValue = value } label: {
                    Text(value).frame(maxWidth: .infinity, minHeight: 32)
                        .background(value == selection.wrappedValue ? Color(rgb: 0x36344e) : .clear,
                                    in: RoundedRectangle(cornerRadius: 9))
                        .contentShape(Rectangle())
                }.foregroundStyle(value == selection.wrappedValue ? Color.ink : Color.muted)
                    .accessibilityAddTraits(value == selection.wrappedValue ? .isSelected : [])
            }
        }.font(.system(size: 13, weight: .medium))
    }

    func programs(_ items: [Program], matching query: String) -> [Program] {
        let terms = query.lowercased().split { $0 == "-" || $0.isWhitespace }
        return items.filter { item in
            let text = (item.Name + " " + item.Process).lowercased()
            return terms.allSatisfy { text.contains(String($0)) }
        }
    }

    func add(_ s: Snapshot) -> some View {
        let kind = model.category
        let query = model.query.trimmingCharacters(in: .whitespacesAndNewlines)
        let prompt = ["Services":"Search services or paste a URL", "Apps":"Search installed apps",
                      "CLI":"Search commands or paths", "IP":"IP address or subnet"][kind] ?? ""
        return VStack(spacing: 8) {
            tabs(["Services","Apps","CLI","IP"], $model.category)
                .onChange(of: model.category) { _ in model.loadCategory(); searching = true }
            search(prompt) {
                if kind == "IP" || (kind == "Services" && query.contains(".")) {
                    model.draft(kind, query)
                } else if kind == "Services" {
                    let names = model.domains.keys.filter { name in
                        name.localizedCaseInsensitiveContains(query) ||
                        model.domains[name, default: []].contains { $0.localizedCaseInsensitiveContains(query) }
                    }
                    if let name = names.first(where: { $0.caseInsensitiveCompare(query) == .orderedSame }) ?? (names.count == 1 ? names.first : nil) {
                        model.draft("Preset", name)
                    }
                } else if let items = model.programs[kind] {
                    let matches = programs(items, matching: query)
                    if let program = matches.first(where: { $0.Name.caseInsensitiveCompare(query) == .orderedSame || $0.Process == query }) ?? (matches.count == 1 ? matches.first : nil) {
                        model.draft(kind, program.Process)
                    } else if matches.isEmpty && query.hasPrefix("/") {
                        model.draft(kind, query)
                    }
                }
            }
            if kind == "IP" {
                Text("Use an IPv4 or IPv6 address, or a subnet such as 203.0.113.0/24.")
                    .foregroundStyle(Color.muted).font(.callout)
                Button("Use address") { model.draft(kind, query) }
                    .buttonStyle(.borderedProminent).disabled(query.isEmpty)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        if kind == "Services" && query.contains(".") {
                            Button { model.draft(kind, query) } label: {
                                Text("Route “" + query + "”").lineLimit(1).foregroundStyle(Color.relay)
                            }.buttonStyle(Row())
                        }
                        if kind == "Services" {
                            let names = model.domains.keys.filter { name in
                                query.isEmpty || name.localizedCaseInsensitiveContains(query) ||
                                model.domains[name, default: []].contains { $0.localizedCaseInsensitiveContains(query) }
                            }.sorted()
                            if names.isEmpty && !query.contains(".") { Text("No matching services").foregroundStyle(Color.muted) }
                            ForEach(names, id: \.self) { name in
                                match(s, "Preset", name, name)
                            }
                        } else if let programs = model.programs[kind] {
                            let matches = self.programs(programs, matching: query)
                            if matches.isEmpty { Text("No matches").foregroundStyle(Color.muted) }
                            ForEach(matches, id: \.Process) { program in
                                match(s, kind, program.Name, program.Process)
                            }
                            if !query.isEmpty {
                                Button { model.draft(kind, query) } label: {
                                    Text("Use literal process “" + query + "”").lineLimit(1).foregroundStyle(Color.relay)
                                }.buttonStyle(Row()).help("Match exactly this process name or path")
                            }
                        } else { ProgressView().controlSize(.small) }
                    }
                }.frame(height: 265).id(kind + query)
            }
        }
    }

    func match(_ s: Snapshot, _ kind: String, _ name: String, _ value: String) -> some View {
        let key = kind == "Preset" ? value : "process:" + value
        let assigned = s.Rules.first { $0.Key == key }
        return Button {
            if let rule = assigned, model.page != .match { model.edit(rule) } else { model.draft(kind, value) }
        } label: {
            HStack {
                symbol(model.category, name, value)
                Text(name).lineLimit(1)
                Spacer()
                if let rule = assigned { destination(rule, s) }
                Image(systemName: "chevron.right").font(.caption).foregroundStyle(Color.muted)
            }
        }.buttonStyle(Row()).help(value)
    }

    func picker(_ s: Snapshot) -> some View {
        let global = model.page == .servers
        let filtered = s.Servers.filter { server in
            let text = server.Name + " " + server.Country + " " + server.Group
            return (model.scope == "All" || (model.scope == "Saved" ? server.Saved : server.Recent >= 0)) &&
                model.query.split(separator: " ").allSatisfy { text.localizedCaseInsensitiveContains(String($0)) }
        }
        let matches = model.scope == "Recent" ? filtered.sorted { $0.Recent < $1.Recent } : filtered
        return VStack(spacing: 5) {
            if global {
                Text("Applies to traffic without a matching rule.").font(.callout).foregroundStyle(Color.muted)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.leading, 7)
                Button { model.change("default", ["Direct": true], to: .home) } label: {
                    HStack { Label("Direct", systemImage: "arrow.right.to.line"); Spacer()
                        if s.Default == "direct" { Image(systemName: "checkmark") }
                        else { Text("Bypass the proxy").foregroundStyle(Color.muted).font(.caption) }
                    }
                }.buttonStyle(Row(selected: s.Default == "direct")).disabled(s.Busy || model.pending)
                    .accessibilityAddTraits(s.Default == "direct" ? .isSelected : [])
            } else {
                if model.page == .route, model.editing?.Blocked == true {
                    Text("Server unavailable. This rule blocks traffic until you choose another route.")
                        .font(.callout).foregroundStyle(Color.danger)
                }
                Button { model.selectDestination(nil) } label: {
                    HStack { Label("Direct", systemImage: "arrow.right.to.line"); Spacer()
                        if model.direct { Image(systemName: "checkmark") }
                        else { Text("Bypass the proxy").foregroundStyle(Color.muted).font(.caption) }
                    }
                }.buttonStyle(Row(selected: model.direct)).accessibilityAddTraits(model.direct ? .isSelected : [])
            }
            search("Search servers") {
                if !s.Busy && !model.pending, matches.count == 1, let server = matches.first { choose(server) }
            }
            HStack {
                tabs(["All","Saved","Recent"], $model.scope)
                Button { model.change("ping") } label: {
                    Image(systemName: "waveform.path.ecg").frame(width: 32, height: 32)
                }.disabled(s.Busy || model.pending || s.Servers.isEmpty).help("Measure latency").accessibilityLabel("Measure latency")
            }
            ScrollView {
                LazyVStack(spacing: 0) {
                    if global && model.scope == "All" && model.query.isEmpty {
                        Button { model.change("fastest", to: .home) } label: {
                            Label("Fastest available", systemImage: "bolt")
                        }.buttonStyle(Row()).disabled(s.Busy || model.pending || s.Servers.isEmpty)
                    }
                    if matches.isEmpty { Text("No matching servers").foregroundStyle(Color.muted).padding() }
                    ForEach(Array(matches.enumerated()), id: \.offset) { _, server in
                        serverRow(server, selected: global ? s.Default == "proxy" && server.target == s.Current : server.target == model.destination)
                    }
                }
            }.frame(height: 215).id(model.query + model.scope)
        }
    }

    func choose(_ server: Server) {
        if model.page == .servers {
            model.change("select", ["Group": server.Group, "Name": server.Name], to: .home)
        } else { model.selectDestination(server.target) }
    }

    func serverRow(_ server: Server, selected: Bool) -> some View {
        HStack(spacing: 0) {
            Button { choose(server) } label: {
                HStack(spacing: 6) {
                    flag(server)
                    Text(server.Label).lineLimit(1)
                    Text(server.Group).font(.caption).foregroundStyle(Color.muted).lineLimit(1)
                    Spacer(minLength: 0)
                    Text(server.Latency).font(.caption).foregroundStyle(Color.muted).fixedSize()
                    if selected { Image(systemName: "checkmark").foregroundStyle(Color.relay) }
                }
            }.buttonStyle(Row(selected: selected)).disabled(model.pending || model.snapshot?.Busy == true)
                .accessibilityAddTraits(selected ? .isSelected : []).help(server.Group + " / " + server.Name)
            Button {
                model.change("favorite", ["Group": server.Group, "Name": server.Name, "Enabled": !server.Saved])
            } label: {
                Image(systemName: server.Saved ? "star.fill" : "star")
                    .foregroundStyle(server.Saved ? Color.relay : Color.muted).frame(width: 26, height: 36)
            }.accessibilityLabel((server.Saved ? "Unsave " : "Save ") + server.Label).disabled(model.pending)
        }
    }

    var confirm: some View {
        VStack(spacing: 12) {
            Text("Delete this rule? Traffic will follow the default routing policy.")
                .foregroundStyle(Color.muted)
            Button { model.saveRule(delete: true) } label: {
                Text("Delete rule").frame(maxWidth: .infinity, minHeight: 38)
                    .foregroundStyle(.black).background(Color.danger, in: RoundedRectangle(cornerRadius: 9))
            }.disabled(model.pending)
            Button("Keep rule") { model.back() }.padding(6)
        }.padding(8)
    }
}
