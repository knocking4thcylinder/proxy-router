// The standalone demo never invokes Go or changes the host.
use super::*;
use serde_json::json;
impl Atlas {
    pub fn simulate(&mut self, request: &Value) -> std::result::Result<Value, String> {
        let s = &mut self.state;
        match request["Action"].as_str().unwrap_or_default() {
            "power" => s.icon = if s.icon == "on" { "off" } else { "on" }.into(),
            "mode" => s.tun = request["Enabled"] == true,
            "experimental" => {
                s.experimental = request["Enabled"] == true;
                if !s.experimental {
                    s.auto = false;
                }
            }
            "auto" => s.auto = request["Enabled"] == true,
            "login" => s.login = request["Enabled"] == true,
            "check" => return Ok(json!("")),
            "subUpdate" | "subUpdateAll" => {
                for sub in &mut s.subscriptions {
                    if request["Action"] == "subUpdateAll" || request["Name"] == sub.name {
                        sub.updated = "just now".into();
                        sub.failed = false;
                    }
                }
            }
            "subAdd" => {
                let Some(host) = request["Value"]
                    .as_str()
                    .and_then(|v| v.strip_prefix("https://"))
                    .and_then(|v| v.split(['/', '?', '#']).next()?.rsplit('@').next())
                    .filter(|v| !v.is_empty())
                else {
                    return Err("Enter a valid HTTPS subscription URL".into());
                };
                let name = request["Name"]
                    .as_str()
                    .filter(|v| !v.is_empty())
                    .unwrap_or(host);
                if s.subscriptions
                    .iter()
                    .any(|sub| sub.name.eq_ignore_ascii_case(name))
                {
                    return Err("Choose another subscription name".into());
                }
                let id = Target {
                    group: name.into(),
                    name: "Paris".into(),
                };
                s.servers.push(Server {
                    id: id.clone(),
                    label: id.name.clone(),
                    country: "France".into(),
                    flag: "🇫🇷".into(),
                    recent: -1,
                    ..Default::default()
                });
                if s.current.name.is_empty() {
                    s.current = id
                }
                s.subscriptions.push(model::Subscription {
                    name: name.into(),
                    servers: 1,
                    updated: "just now".into(),
                    ..Default::default()
                });
            }
            "subRemove" => {
                s.subscriptions.retain(|sub| sub.name != request["Name"]);
                s.servers
                    .retain(|server| server.id.group != request["Name"]);
                if request["Name"] == s.current.group {
                    s.current = Target::default();
                    s.auto = false;
                }
                for rule in &mut s.rules {
                    if request["Name"] == rule.group {
                        rule.blocked = true
                    }
                }
            }
            "favorite" => {
                if let Some(server) = s
                    .servers
                    .iter_mut()
                    .find(|v| v.id.name == request["Name"] && v.id.group == request["Group"])
                {
                    server.saved = !server.saved
                }
            }
            "ping" => return Err("Demo uses sample latencies".into()),
            "fastest" => {
                s.current = s.servers.first().ok_or("No servers to test")?.id.clone();
                s.default = "proxy".into()
            }
            "select" => {
                s.current = serde_json::from_value(request.clone()).unwrap();
                s.default = "proxy".into()
            }
            "default" => s.default = "direct".into(),
            "catalog" => {
                return Ok(
                    json!({"GitHub":["github.com","githubusercontent.com"],"Telegram":["telegram.org"],"YouTube":["youtube.com"]}),
                );
            }
            "apps" => {
                return Ok(
                    json!([{"Name":"Telegram","Process":"telegram-desktop"},{"Name":"Firefox","Process":"firefox"}]),
                );
            }
            "commands" => {
                return Ok(
                    json!([{"Name":"Terminal","Process":"konsole"},{"Name":"curl","Process":"curl"}]),
                );
            }
            "validate" => {
                let kind = request["Kind"].as_str().unwrap();
                let value = request["Value"].as_str().unwrap();
                let key = match kind {
                    "Preset" => value.into(),
                    "IP" => format!("ip:{value}"),
                    "Services" => format!("domain:{value}"),
                    _ => format!("process:{value}"),
                };
                return Ok(
                    json!({"Key":key,"Title":value,"Kind":if kind=="Preset"{"Services"}else{kind},"Value":value}),
                );
            }
            "delete" => s.rules.retain(|r| r.key != self.draft.original),
            "save" => {
                let mut r = self.draft.matched.clone();
                r.alias = self.draft.alias.clone();
                r.section = self.draft.section.trim().into();
                r.set_target(&self.draft);
                if let Some(old) = s.rules.iter_mut().find(|v| v.key == self.draft.original) {
                    *old = r
                } else {
                    s.rules.push(r)
                }
            }
            "section" | "sectionTarget" => {
                for r in &mut s.rules {
                    if r.section == request["PreviousSection"] {
                        if request["Action"] == "section" {
                            r.section = request["Section"].as_str().unwrap().into()
                        } else {
                            r.set_target(&self.draft)
                        }
                    }
                }
            }
            _ => return Err("Open the live panel to use this action.".into()),
        }
        s.note = if s.icon != "on" {
            "Disconnected".into()
        } else if s.tun {
            format!("{} rules live", s.rules.len())
        } else {
            "Proxy only · Rules paused".into()
        };
        Ok(Value::Null)
    }
}
impl Rule {
    fn set_target(&mut self, d: &rules::Draft) {
        let id = d.target.clone().unwrap_or_default();
        self.direct = d.direct;
        self.group = id.group;
        self.server = id.name;
    }
}
