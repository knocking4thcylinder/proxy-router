use std::{env, fs, path::PathBuf};

fn main() {
    // Reuse the same artwork as the WinUI package. Include only flags and
    // service badges, not the unrelated tray assets.
    let mut arms = String::new();
    for dir in ["flags", "icons"] {
        let path = PathBuf::from("../../internal/cli").join(dir);
        println!("cargo:rerun-if-changed={}", path.display());
        let mut files: Vec<_> = fs::read_dir(path)
            .unwrap()
            .map(|e| e.unwrap().path())
            .collect();
        files.sort();
        for file in files {
            if file.extension().and_then(|v| v.to_str()) != Some("png") {
                continue;
            }
            let name = file.file_stem().unwrap().to_str().unwrap();
            if dir == "icons" && !name.starts_with("app-") {
                continue;
            }
            arms.push_str(&format!(
                "{name:?}=>include_bytes!({:?}),",
                file.canonicalize().unwrap()
            ));
        }
    }
    fs::write(
        PathBuf::from(env::var_os("OUT_DIR").unwrap()).join("badges.rs"),
        format!(
            "fn bytes(name:&str)->Option<&'static [u8]>{{Some(match name{{{arms}_=>return None}})}}"
        ),
    )
    .unwrap();
}
