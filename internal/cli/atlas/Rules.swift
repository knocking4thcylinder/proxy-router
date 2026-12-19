import SwiftUI

extension AtlasView {
    func ruleList(_ state: Snapshot) -> some View {
        let sections = RuleSection.sections(state.Rules)
        let height = sections.reduce(0) { total, group in
            total + (group.id.isEmpty ? 0 : 34) +
                (model.collapsed.contains(group.id) ? 0 : group.rules.count * 48)
        }
        return ScrollView {
            LazyVStack(spacing: 0) {
                ForEach(sections) { group in
                    if !group.id.isEmpty { groupHeading(group) }
                    if !model.collapsed.contains(group.id) {
                        ForEach(group.rules, id: \.Key) { rule in
                            ruleRow(rule, state)
                        }
                    }
                }
            }
        }
        .frame(height: CGFloat(min(height, 260)))
        .padding(.horizontal, 12).padding(.top, 6)
    }

    func groupHeading(_ group: RuleSection) -> some View {
        HStack(spacing: 4) {
            Button {
                if !model.collapsed.insert(group.id).inserted { model.collapsed.remove(group.id) }
            } label: {
                HStack {
                    Image(systemName: model.collapsed.contains(group.id) ? "chevron.right" : "chevron.down")
                        .frame(width: 19)
                    Text(group.id).fontWeight(.semibold).lineLimit(1)
                    Text(String(group.rules.count)).foregroundStyle(Color.muted)
                    if group.rules.contains(where: { $0.Blocked }) {
                        Image(systemName: "exclamationmark.circle").foregroundStyle(Color.danger)
                    }
                    Spacer()
                }.contentShape(Rectangle())
            }.accessibilityValue(model.collapsed.contains(group.id) ? "Collapsed" : "Expanded")
            Button { model.editGroup(group.id) } label: {
                Image(systemName: "ellipsis").frame(width: 32, height: 32).contentShape(Rectangle())
            }.accessibilityLabel("Edit group " + group.id).help("Edit group")
        }.font(.system(size: 13)).foregroundStyle(Color.relay).padding(.leading, 8).frame(height: 34)
    }

    func ruleRow(_ rule: Rule, _ s: Snapshot) -> some View {
        Button { model.edit(rule) } label: {
            HStack(spacing: 8) {
                symbol(rule.Kind, rule.Title, rule.Value)
                // Measure both labels at their natural width. Neither should
                // collapse to an ellipsis to accommodate the other.
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) {
                        Text(rule.displayName).fixedSize()
                        line(rule).frame(minWidth: 18)
                        destination(rule, s).fixedSize()
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        Text(rule.displayName).lineLimit(1).truncationMode(.middle)
                        destination(rule, s).foregroundStyle(Color.muted)
                    }.frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .opacity(s.Icon == "on" && s.Tun ? 1 : 0.65)
            .frame(height: 46)
        }.buttonStyle(Row()).frame(height: 48)
            .help(rule.Value + " → " + (rule.Direct ? "Direct" : rule.Server))
            .onHover { over in
                model.preview = over && !rule.Direct && !rule.Blocked ? rule.target : nil
            }
    }

    func field(_ title: String, _ hint: String, _ value: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).font(.callout).foregroundStyle(Color.muted)
            EditorField(hint: hint, value: value)
        }
    }

    func commit(_ label: String, enabled: Bool = true, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(label).fontWeight(.semibold).frame(maxWidth: .infinity, minHeight: 38)
                .foregroundStyle(enabled ? Color(rgb: 0x1c1a26) : Color.muted)
                .background(Color.relay.opacity(enabled ? 1 : 0.14), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        }.disabled(!enabled || model.pending)
    }

    func chosen(_ s: Snapshot) -> String {
        if model.direct { return "Direct" }
        guard let id = model.destination else { return "Choose…" }
        return s.find(id)?.Label ?? id.Name
    }

    @ViewBuilder func ruleEditor(_ s: Snapshot) -> some View {
        if let rule = model.editing {
            VStack(spacing: 12) {
                field("Rule name", rule.Title, $model.alias)
                HStack(alignment: .bottom, spacing: 6) {
                    field("Group", "Ungrouped", $model.section)
                    Menu {
                        Button("Ungrouped") { model.section = "" }
                        ForEach(RuleSection.sections(s.Rules).filter { !$0.id.isEmpty }) { group in
                            Button(group.id) { model.section = group.id }
                        }
                    } label: { Image(systemName: "folder").frame(width: 32, height: 36) }
                        .menuStyle(.borderlessButton).fixedSize().accessibilityLabel("Choose existing group")
                }
                VStack(spacing: 0) {
                    option("Match", "scope", rule.Title) {
                        model.category = rule.Kind
                        model.show(.match)
                        if rule.Kind == "IP" || rule.Key.hasPrefix("domain:") { model.query = rule.Value }
                    }.help(rule.Value)
                    option("Destination", "arrow.triangle.branch", chosen(s)) { model.show(.route) }
                    if let id = model.destination, s.find(id) == nil {
                        Text("Server unavailable. Matching traffic is blocked.").font(.caption).foregroundStyle(Color.danger)
                    }
                }
                commit(model.adding ? "Add rule" : "Save changes", enabled: model.direct || model.destination != nil) {
                    model.saveRule()
                }
                if !model.adding {
                    Button("Delete rule…") { model.show(.delete) }.foregroundStyle(Color.danger).padding(.vertical, 4)
                }
            }.padding(.top, 6).disabled(model.pending)
        }
    }

    @ViewBuilder func groupEditor(_ s: Snapshot) -> some View {
        let members = s.Rules.filter { $0.Section == model.originalSection }
        let name = model.section.trimmingCharacters(in: .whitespacesAndNewlines)
        VStack(spacing: 12) {
            if model.page == .group {
                field("Group name", "Group", $model.section)
                commit("Rename group", enabled: !name.isEmpty && name != model.originalSection) { model.saveGroup() }
                Divider()
                option("Change destination for all", "arrow.triangle.branch") { model.show(.groupRoute) }
                Button("Ungroup rules…") { model.show(.ungroup) }.foregroundStyle(Color.relay)
            } else {
                let removing = model.page == .ungroup
                Text(removing ? "Remove “\(model.originalSection)” and keep its rules and destinations?" :
                    "Route every rule in “\(model.originalSection)” through \(model.direct ? "Direct" : chosen(s))?")
                    .fixedSize(horizontal: false, vertical: true)
                ScrollView {
                    VStack(alignment: .leading, spacing: 5) {
                        ForEach(members, id: \.Key) { rule in
                            Text(rule.displayName).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }.frame(height: CGFloat(min(members.count, 6)) * 23)
                commit(removing ? "Ungroup" : "Apply to all") { model.saveGroup(target: !removing, remove: removing) }
                Button("Cancel") { model.show(.group) }
            }
        }.padding(.top, 6).disabled(model.pending)
    }
}

private struct EditorField: View {
    let hint: String
    @Binding var value: String
    @FocusState private var active: Bool
    var body: some View {
        TextField(hint, text: $value).textFieldStyle(.plain).focused($active)
            .padding(.horizontal, 10).frame(height: 36)
            .background(Color(rgb: 0x14151a), in: RoundedRectangle(cornerRadius: 10))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(active ? Color.relay : Color.white.opacity(0.08)))
    }
}
