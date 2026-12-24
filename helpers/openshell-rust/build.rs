use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::env;
use std::error::Error;
use std::fs;
use std::path::Path;
use std::process::Command;

fn collect(dir: &Path, files: &mut BTreeMap<String, Vec<u8>>) -> Result<(), Box<dyn Error>> {
    for entry in fs::read_dir(dir)? {
        let entry = entry?;
        let path = entry.path();
        if entry.file_type()?.is_dir() {
            collect(&path, files)?;
        } else if entry.file_type()?.is_file() {
            files.insert(
                path.to_str().ok_or("invalid crate path")?.into(),
                fs::read(path)?,
            );
        } else {
            return Err("unsupported crate source entry".into());
        }
    }
    Ok(())
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

fn main() -> Result<(), Box<dyn Error>> {
    for name in [
        "src",
        "Cargo.toml",
        "Cargo.lock",
        "build.rs",
        "build-release.py",
        "rustc-remap.py",
    ] {
        println!("cargo:rerun-if-changed={name}");
    }
    let mut files = BTreeMap::new();
    collect(Path::new("src"), &mut files)?;
    for name in [
        "Cargo.toml",
        "build.rs",
        "build-release.py",
        "rustc-remap.py",
    ] {
        files.insert(name.into(), fs::read(name)?);
    }
    let launcher = "launcher/launcher.sh";
    let path = Path::new(launcher);
    println!("cargo:rerun-if-changed={}", path.display());
    files.insert(launcher.into(), fs::read(path)?);
    let mut hash = Sha256::new();
    for (name, data) in files {
        hash.update((name.len() as u64).to_be_bytes());
        hash.update(name.as_bytes());
        hash.update((data.len() as u64).to_be_bytes());
        hash.update(data);
    }
    let lock = Sha256::digest(fs::read("Cargo.lock")?);
    let version = Command::new(env::var_os("RUSTC").ok_or("missing rustc")?)
        .arg("-V")
        .output()?;
    if !version.status.success() {
        return Err("cannot identify the Cargo compiler".into());
    }
    let producer = serde_json::json!({
        "inputs": {
            "schema": 1, "source_sha256": hex(&hash.finalize()),
            "dependencies_sha256": hex(&lock)
        },
        "rustc_version": std::str::from_utf8(&version.stdout)?.trim_end(),
        "target": env::var("TARGET")?,
        "profile": env::var("PROFILE")?,
        "opt_level": env::var("OPT_LEVEL")?,
        "debug": env::var("DEBUG")?,
    });
    let out = env::var_os("OUT_DIR").ok_or("missing Cargo output directory")?;
    fs::write(
        Path::new(&out).join("producer.json"),
        serde_json::to_vec(&producer)?,
    )?;
    Ok(())
}
