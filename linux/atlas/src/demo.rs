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
                s.current = s.servers[0].id.clone();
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
