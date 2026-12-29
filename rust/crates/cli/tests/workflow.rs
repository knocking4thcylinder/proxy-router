//! End-to-end checks for the Rust CLI against a throwaway config directory.

use std::path::Path;
use std::process::Command;
use std::process::Output;

fn cli() -> Command {
    Command::new(env!("CARGO_BIN_EXE_proxy-router"))
}

fn run(dir: &Path, args: &[&str]) -> Output {
    cli()
        .arg("--dir")
        .arg(dir)
        .args(args)
        .output()
        .expect("run proxy-router")
}

fn ok(dir: &Path, args: &[&str]) -> String {
    let out = run(dir, args);
    assert!(
        out.status.success(),
        "proxy-router {args:?} failed:\nstdout: {}\nstderr: {}",
        String::from_utf8_lossy(&out.stdout),
        String::from_utf8_lossy(&out.stderr)
    );
    String::from_utf8_lossy(&out.stdout).to_string()
}

#[test]
fn init_add_select_and_generate() {
    let dir = tempfile::tempdir().unwrap();
    ok(dir.path(), &["init"]);
    assert!(dir.path().join("config.yaml").is_file());
    assert!(dir.path().join("routing.yaml").is_file());

    ok(
        dir.path(),
        &[
            "add",
            "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls#DE",
        ],
    );

    let listed = ok(dir.path(), &["list", "--json"]);
    let json: serde_json::Value = serde_json::from_str(&listed).unwrap();
    assert_eq!(json["servers"].as_array().unwrap().len(), 1);
    assert_eq!(json["servers"][0]["name"], "DE");
    assert_eq!(json["servers"][0]["protocol"], "vless");

    ok(dir.path(), &["use", "1"]);
    let state: serde_json::Value =
        serde_json::from_slice(&std::fs::read(dir.path().join("state.json")).unwrap()).unwrap();
    assert_eq!(state["selected"]["name"], "DE");

    let config = ok(dir.path(), &["config"]);
    let cfg: serde_json::Value = serde_json::from_str(&config).unwrap();
    assert_eq!(cfg["outbounds"][0]["tag"], "proxy");
    assert!(cfg["inbounds"].as_array().unwrap().len() >= 2);
    assert_eq!(cfg["routing"]["domainStrategy"], "IPIfNonMatch");
}

#[test]
fn rejects_unknown_group_and_bad_rule_typo() {
    let dir = tempfile::tempdir().unwrap();
    ok(dir.path(), &["init"]);
    let out = run(dir.path(), &["list", "-g", "nope"]);
    assert!(!out.status.success());

    // A typo in routing.yaml is an error, not a silently ignored key.
    std::fs::write(
        dir.path().join("routing.yaml"),
        "rules:\n  - outbound: direct\n    domian: example.com\n",
    )
    .unwrap();
    let out = run(dir.path(), &["config"]);
    assert!(!out.status.success());
    assert!(
        String::from_utf8_lossy(&out.stderr).contains("unknown field"),
        "{}",
        String::from_utf8_lossy(&out.stderr)
    );
}

#[test]
fn sub_add_requires_https_without_override() {
    let dir = tempfile::tempdir().unwrap();
    ok(dir.path(), &["init"]);
    let out = run(dir.path(), &["sub", "add", "http://example.com/sub"]);
    assert!(!out.status.success());
    assert!(
        String::from_utf8_lossy(&out.stderr).contains("plain http"),
        "{}",
        String::from_utf8_lossy(&out.stderr)
    );
}

#[test]
fn background_process_starts_reports_and_stops() {
    use std::os::unix::fs::PermissionsExt;

    let dir = tempfile::tempdir().unwrap();
    ok(dir.path(), &["init"]);
    ok(
        dir.path(),
        &[
            "add",
            "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls#DE",
        ],
    );
    ok(dir.path(), &["use", "1"]);

    // A stand-in for the Xray sidecar. `start` waits for the configured
    // listener, so the fake binds the one SOCKS port this test uses.
    std::fs::write(
        dir.path().join("config.yaml"),
        "listen:\n  socks: 127.0.0.1:18099\n  http: \"\"\n",
    )
    .unwrap();
    // The fake listener needs no GeoIP or GeoSite downloads.
    std::fs::write(
        dir.path().join("routing.yaml"),
        "default: proxy\nrules: []\n",
    )
    .unwrap();
    let fake = dir.path().join("fake-xray");
    std::fs::write(
        &fake,
        "#!/bin/sh\npython3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind((\"127.0.0.1\",18099)); s.listen(); time.sleep(30)'\n",
    )
    .unwrap();
    std::fs::set_permissions(&fake, std::fs::Permissions::from_mode(0o700)).unwrap();

    let start = Command::new(env!("CARGO_BIN_EXE_proxy-router"))
        .arg("--dir")
        .arg(dir.path())
        .arg("start")
        .env("PROXY_ROUTER_XRAY", &fake)
        .output()
        .unwrap();
    assert!(
        start.status.success(),
        "start failed: {}",
        String::from_utf8_lossy(&start.stderr)
    );

    let status = Command::new(env!("CARGO_BIN_EXE_proxy-router"))
        .arg("--dir")
        .arg(dir.path())
        .arg("status")
        .arg("--json")
        .output()
        .unwrap();
    let json: serde_json::Value = serde_json::from_slice(&status.stdout).unwrap();
    assert_eq!(json["running"], true);
    assert_eq!(json["mode"], "proxy");

    let stop = Command::new(env!("CARGO_BIN_EXE_proxy-router"))
        .arg("--dir")
        .arg(dir.path())
        .arg("stop")
        .output()
        .unwrap();
    assert!(stop.status.success());

    let status = Command::new(env!("CARGO_BIN_EXE_proxy-router"))
        .arg("--dir")
        .arg(dir.path())
        .arg("status")
        .arg("--json")
        .output()
        .unwrap();
    let json: serde_json::Value = serde_json::from_slice(&status.stdout).unwrap();
    assert_eq!(json["running"], false);
}
