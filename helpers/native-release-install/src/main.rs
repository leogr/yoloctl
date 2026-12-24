use flate2::read::MultiGzDecoder;
use reqwest::{Client, Response};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha512};
use std::env;
use std::error::Error;
use std::ffi::OsString;
use std::fs::{self, DirBuilder, File, OpenOptions, Permissions};
use std::io::{self, Read, Write};
use std::os::unix::fs::{DirBuilderExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

type Result<T> = std::result::Result<T, Box<dyn Error>>;
const SOCKET_FAIL_SAFE: Duration = Duration::from_secs(120);
const MANIFEST_LIMIT: usize = 1024 * 1024;
const ARCHIVE_LIMIT: usize = 512 * 1024 * 1024;
const MEMBER_LIMIT: u64 = 1024 * 1024 * 1024;

#[derive(Deserialize)]
struct Release {
    manifest_base: String,
    artifact_base: String,
    member: String,
    binary: PathBuf,
}

#[derive(Deserialize)]
struct Manifest {
    version: String,
    url: String,
    sha512: String,
}

#[derive(Serialize)]
struct Metadata<'a> {
    version: &'a str,
    sha512: &'a str,
}

fn architecture() -> Result<&'static str> {
    match (env::consts::OS, env::consts::ARCH) {
        ("linux", "x86_64") => Ok("amd64"),
        ("linux", "aarch64") => Ok("arm64"),
        _ => Err("native release requires Linux amd64 or arm64".into()),
    }
}

fn sibling(binary: &Path, suffix: &str) -> PathBuf {
    let mut name = OsString::from(binary);
    name.push(suffix);
    name.into()
}

fn valid_version(version: &str) -> bool {
    let separator = version.find(['-', '+']);
    let core = if let Some(i) = separator {
        let suffix = &version[i + 1..];
        if suffix.is_empty()
            || !suffix
                .bytes()
                .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'.' | b'-'))
        {
            return false;
        }
        &version[..i]
    } else {
        version
    };
    let mut parts = core.split('.');
    (0..3).all(|_| {
        parts
            .next()
            .is_some_and(|p| !p.is_empty() && p.bytes().all(|c| c.is_ascii_digit()))
    }) && parts.next().is_none()
}

fn decode_manifest(raw: &[u8]) -> Result<Manifest> {
    let mut expanded = Vec::new();
    let json = if raw.starts_with(b"\x1f\x8b") {
        MultiGzDecoder::new(raw)
            .take(MANIFEST_LIMIT as u64 + 1)
            .read_to_end(&mut expanded)?;
        if expanded.len() > MANIFEST_LIMIT {
            return Err("decompressed native manifest too large".into());
        }
        &expanded
    } else {
        raw
    };
    let manifest: Manifest = serde_json::from_slice(json)?;
    if !valid_version(&manifest.version) {
        return Err("invalid native version".into());
    }
    if manifest.sha512.len() != 128 || !manifest.sha512.bytes().all(|c| c.is_ascii_hexdigit()) {
        return Err("invalid SHA512".into());
    }
    Ok(manifest)
}

async fn read_manifest(client: &Client, url: &str) -> Result<Manifest> {
    let mut response = client.get(url).send().await?.error_for_status()?;
    let mut raw = Vec::new();
    while let Some(chunk) = response.chunk().await? {
        if raw.len() + chunk.len() > MANIFEST_LIMIT {
            return Err("native manifest too large".into());
        }
        raw.extend_from_slice(&chunk);
    }
    decode_manifest(&raw)
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

async fn copy_archive(mut response: Response, file: &mut File) -> Result<String> {
    let mut hash = Sha512::new();
    let mut size = 0;
    while let Some(chunk) = response.chunk().await? {
        size += chunk.len();
        if size > ARCHIVE_LIMIT {
            return Err("native archive too large".into());
        }
        hash.update(&chunk);
        file.write_all(&chunk)?;
    }
    Ok(hex(&hash.finalize()))
}

async fn fetch_archive(
    client: &Client,
    release: &Release,
    manifest: &Manifest,
    path: &Path,
) -> Result<()> {
    if !manifest.url.starts_with(&release.artifact_base) {
        return Err("artifact URL outside distribution".into());
    }
    let response = client.get(&manifest.url).send().await?.error_for_status()?;
    if !response.url().as_str().starts_with(&release.artifact_base) {
        return Err("artifact redirect outside distribution".into());
    }
    let actual = copy_archive(response, &mut File::create(path)?).await?;
    if !actual.eq_ignore_ascii_case(&manifest.sha512) {
        return Err("native archive SHA512 mismatch".into());
    }
    Ok(())
}

fn stage_binary(archive: File, member: &str, staged: &Path) -> Result<()> {
    let mut tar = tar::Archive::new(MultiGzDecoder::new(archive));
    let mut regular = false;
    for entry in tar.entries()? {
        let mut entry = entry?;
        if entry.path_bytes() != member.as_bytes() {
            continue;
        }
        // The last occurrence of the named member wins. Ignore every other
        // path and never use the archive's filesystem metadata.
        regular = entry.header().entry_type().is_file() && entry.size() <= MEMBER_LIMIT;
        if regular {
            let mut dest = File::create(staged)?;
            io::copy(&mut entry, &mut dest)?;
            dest.set_permissions(Permissions::from_mode(0o755))?;
            dest.sync_all()?;
        }
    }
    if !regular {
        return Err("missing or invalid native binary archive member".into());
    }
    Ok(())
}

fn publish(parent: &Path, binary: &Path, staged: &Path, metadata: &Path) -> io::Result<()> {
    let directory = File::open(parent)?;
    let installed_metadata = sibling(binary, ".json");
    match fs::remove_file(&installed_metadata) {
        Err(err) if err.kind() == io::ErrorKind::NotFound => {}
        result => result?,
    }
    directory.sync_all()?;
    fs::rename(staged, binary)?;
    directory.sync_all()?;
    fs::rename(metadata, installed_metadata)?;
    directory.sync_all()
}

async fn install(client: &Client, release: &Release) -> Result<String> {
    let binary = &release.binary;
    let parent = binary.parent().ok_or("native executable has no parent")?;
    DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(parent)?;
    let lock = OpenOptions::new()
        .append(true)
        .create(true)
        .open(sibling(binary, ".lock"))?;
    lock.lock()?;
    let url = format!("{}{}.json", release.manifest_base, architecture()?);
    let manifest = read_manifest(client, &url).await?;
    let temp = tempfile::Builder::new()
        .prefix(".install-")
        .tempdir_in(parent)?;
    let archive = temp.path().join("release.tar.gz");
    fetch_archive(client, release, &manifest, &archive).await?;
    let staged = temp.path().join("binary");
    stage_binary(File::open(archive)?, &release.member, &staged)?;
    let metadata = temp.path().join("metadata.json");
    let file = File::create(&metadata)?;
    serde_json::to_writer(
        &file,
        &Metadata {
            version: &manifest.version,
            sha512: &manifest.sha512,
        },
    )?;
    file.sync_all()?;
    publish(parent, binary, &staged, &metadata)?;
    Ok(manifest.version)
}

fn run() -> Result<()> {
    let argument = env::args()
        .nth(1)
        .ok_or("native release specification is required")?;
    let release = serde_json::from_str(&argument)?;
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?;
    let version = runtime.block_on(async {
        let client = Client::builder()
            .https_only(true)
            .connect_timeout(SOCKET_FAIL_SAFE)
            .read_timeout(SOCKET_FAIL_SAFE)
            .build()?;
        install(&client, &release).await
    })?;
    println!("{version}");
    Ok(())
}

fn main() -> ExitCode {
    if let Err(err) = run() {
        let mut diagnostic = format!("native release install: {err}");
        let mut cause = err.source();
        while let Some(error) = cause {
            diagnostic.push_str(&format!(": {error}"));
            cause = error.source();
        }
        eprintln!("{diagnostic}");
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn failed_metadata_publication_leaves_unknown_version_and_retry_repairs_it() {
        let temp = tempfile::tempdir().unwrap();
        let parent = temp.path();
        let binary = parent.join("agy");
        let staged = parent.join("staged");
        let metadata = parent.join("metadata");
        let installed_metadata = sibling(&binary, ".json");
        fs::write(&binary, "old binary").unwrap();
        fs::write(&staged, "first new binary").unwrap();
        fs::write(&installed_metadata, "old version").unwrap();

        // Simulate interruption after the executable rename, before metadata.
        assert!(publish(parent, &binary, &staged, &metadata).is_err());
        assert_eq!(fs::read_to_string(&binary).unwrap(), "first new binary");
        assert!(!installed_metadata.exists());

        fs::write(&staged, "second new binary").unwrap();
        fs::write(&metadata, "second new version").unwrap();
        publish(parent, &binary, &staged, &metadata).unwrap();
        assert_eq!(fs::read_to_string(binary).unwrap(), "second new binary");
        assert_eq!(
            fs::read_to_string(installed_metadata).unwrap(),
            "second new version"
        );
    }
}
