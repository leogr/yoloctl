//! Check the files in the release projection against the controller's selected bytes.
use crate::{
    elf, fs,
    material::{Owner, Selection},
    record::Platform,
    wire,
};
use serde::Serialize;
use sha2::{Digest, Sha256};
use std::collections::BTreeSet;
use std::fs::File;
use std::io::{self, Read, Write};
use std::os::fd::AsFd;
use std::os::unix::fs::MetadataExt;

const FILE_LIMIT: u64 = 512 << 20;
const MEMBERS: [&[u8]; 5] = [
    b"install.json",
    b"openshell-sandbox",
    b"openshell-supervisor",
    b"qualification.json",
    b"sandbox-policy.rego",
];

/// Lets io::copy feed the hash.
struct HashWriter(Sha256);

impl Write for HashWriter {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        self.0.update(bytes);
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

pub(crate) fn executable(
    dir: &File,
    name: &[u8],
    digest: &str,
    owner: Owner,
) -> Result<File, String> {
    let file = fs::regular(dir, name, 0o555, owner.0, owner.1, FILE_LIMIT)?;
    let mut hash = HashWriter(Sha256::new());
    io::copy(&mut (&file).take(FILE_LIMIT + 1), &mut hash).map_err(|e| e.to_string())?;
    if wire::hex(&hash.0.finalize()) != digest {
        return Err("installed executable digest mismatch".into());
    }
    Ok(file)
}

pub(crate) fn verify_loader(file: &File, expected: &str) -> Result<(), String> {
    if elf::loader(file, elf::ARCH).map_err(|e| e.to_string())? != expected {
        return Err("installed ELF loader differs from qualification".into());
    }
    Ok(())
}

#[derive(Serialize)]
struct InstallRecord<'a> {
    qualification: &'a str,
    architecture: &'a str,
    artifacts: &'a Platform,
    rego_sha256: &'a str,
}

pub(crate) fn verify_pair(
    parent: &File,
    selection: &Selection<'_>,
    manifest: &[u8],
    rego: &[u8],
    owner: Owner,
) -> Result<(), String> {
    let dir = fs::open_at(
        parent.as_fd(),
        c"runtime",
        libc::O_RDONLY | libc::O_DIRECTORY | libc::O_CLOEXEC | libc::O_NOFOLLOW,
    )?;
    let st = dir.metadata().map_err(|e| e.to_string())?;
    if (st.uid(), st.gid()) != owner || st.mode() & 0o7777 != 0o555 {
        return Err("invalid installed release directory".into());
    }
    let entries = rustix::fs::Dir::read_from(&dir).map_err(|e| e.to_string())?;
    let mut missing = BTreeSet::from(MEMBERS);
    for entry in entries {
        let entry = entry.map_err(|e| e.to_string())?;
        let name = entry.file_name().to_bytes();
        if name != b"." && name != b".." && !missing.remove(name) {
            return Err("unexpected installed release member".into());
        }
    }
    if !missing.is_empty() {
        return Err("incomplete installed release".into());
    }
    let p = selection.platform;
    for (artifact, loader) in [
        (&p.boundary, &p.boundary_loader),
        (&p.supervisor, &p.supervisor_loader),
    ] {
        let file = executable(
            &dir,
            artifact.member.as_bytes(),
            &artifact.binary_sha256,
            owner,
        )?;
        verify_loader(&file, loader)?;
    }
    // The existing install verifier compares the receipt to canonical bytes.
    let receipt = wire::marshal(&InstallRecord {
        qualification: selection.qualification,
        architecture: elf::ARCH,
        artifacts: p,
        rego_sha256: selection.rego_sha256,
    })
    .map_err(|e| e.to_string())?;
    for (name, expected) in [
        (b"install.json".as_slice(), receipt.as_slice()),
        (b"qualification.json", manifest),
        (b"sandbox-policy.rego", rego),
    ] {
        let file = fs::regular(&dir, name, 0o444, owner.0, owner.1, FILE_LIMIT)?;
        if fs::read_bounded(file, expected.len() as u64)? != expected {
            return Err("installed release metadata differs from selection".into());
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{material::Material, record::Record};
    use std::{env, fs as host};

    #[test]
    #[ignore = "the controller's TestRustInstalledMaterial supplies the temporary release"]
    fn controller_material() {
        let expected: Record =
            crate::json::decode(&host::read("expected-record.json").unwrap()).unwrap();
        let launch = expected.launch.helper_launch();
        let manifest = host::read("expected-manifest.json").unwrap();
        let id = wire::sha256(&manifest);
        let selection = Selection {
            qualification: &id,
            platform: &expected.artifacts,
            rego_sha256: &expected.files["supervisor/sandbox-policy.rego"],
            helper_sha256: &launch.helper_sha256,
        };
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        let native = File::open(env::var_os("YOLOCTL_TEST_NATIVE").unwrap()).unwrap();
        let release = File::open(".").unwrap();
        let result = Material::read_at(&native, &selection, &launch, owner, owner, owner).and_then(
            |material| {
                assert_eq!(material.files.len(), 8);
                verify_pair(
                    &release,
                    &selection,
                    &manifest,
                    &material.files["supervisor/sandbox-policy.rego"],
                    owner,
                )
            },
        );
        host::write("rust-result", result.is_ok().to_string()).unwrap();
    }
}
