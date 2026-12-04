//! A confined boundary reads the mediated resolver through the image's ordinary path.
use crate::{fs, views};
use rustix::{
    fs::{self as rfs, Mode, OFlags, ResolveFlags},
    mount::MountFlags,
};
use std::fs::File;
use std::io::{self, Read, Write};
use std::os::fd::AsRawFd;
use std::os::unix::{ffi::OsStrExt, fs::MetadataExt};
use std::path::{Path, PathBuf};

const CONTENT: &[u8] = b"nameserver 127.0.0.53\nsearch .\n";

pub(super) fn prepare(workdir: &str) -> io::Result<()> {
    views::require_private_child()?;
    let root = File::from(rfs::open(
        c"/",
        OFlags::PATH | OFlags::DIRECTORY | OFlags::CLOEXEC,
        Mode::empty(),
    )?);
    let (_image_file, target) = selected_target(&root, workdir)?;
    let private = fs::directory(b"/.openshell", true).map_err(io::Error::other)?;
    install(&root, &private, &target, views::bind_file)
}

fn open_resolver(root: &File, flags: OFlags) -> io::Result<File> {
    Ok(rfs::openat2(
        root,
        c"etc/resolv.conf",
        flags | OFlags::CLOEXEC,
        Mode::empty(),
        ResolveFlags::IN_ROOT | ResolveFlags::NO_MAGICLINKS,
    )?
    .into())
}

fn selected_target(root: &File, workdir: &str) -> io::Result<(File, PathBuf)> {
    let fd = open_resolver(root, OFlags::PATH)?;
    if !fd.metadata()?.is_file() {
        return Err(io::Error::other("resolver is not a regular file"));
    }
    let path = std::fs::read_link(format!("/proc/thread-self/fd/{}", fd.as_raw_fd()))?;
    if !allowed_target(&path, workdir) {
        return Err(io::Error::other("invalid boundary resolver target"));
    }
    Ok((fd, path))
}

fn allowed_target(path: &Path, workdir: &str) -> bool {
    let raw = path.as_os_str().as_bytes();
    if !fs::clean_absolute(raw)
        || raw == b"/"
        || raw.iter().any(|b| matches!(b, 0 | b'\r' | b'\n'))
        || workdir.is_empty()
    {
        return false;
    }
    [
        workdir,
        "/.openshell",
        "/home/sandbox",
        "/opt/yoloctl",
        "/proc",
        "/sys",
        "/dev",
        "/run/yoloctl",
        "/run/openshell",
    ]
    .iter()
    .all(|protected| !path.starts_with(protected) && !Path::new(protected).starts_with(path))
}

fn install(
    root: &File,
    private: &File,
    target: &Path,
    bind: impl FnOnce(&File, &Path, MountFlags) -> io::Result<()>,
) -> io::Result<()> {
    let mut source = File::from(rfs::openat(
        private,
        c"resolv.conf",
        OFlags::RDWR | OFlags::CREATE | OFlags::EXCL | OFlags::NOFOLLOW | OFlags::CLOEXEC,
        Mode::RUSR | Mode::WUSR,
    )?);
    source.write_all(CONTENT)?;
    rfs::fchmod(&source, Mode::from_bits_retain(0o444))?;
    bind(
        &source,
        target,
        MountFlags::RDONLY | MountFlags::NOEXEC | MountFlags::NOSUID | MountFlags::NODEV,
    )?;
    let check = open_resolver(root, OFlags::RDONLY | OFlags::NONBLOCK)?;
    let mut bytes = Vec::new();
    (&check)
        .take(CONTENT.len() as u64 + 1)
        .read_to_end(&mut bytes)?;
    let actual = check.metadata()?;
    fs::close(check).map_err(io::Error::other)?;
    let expected = source.metadata()?;
    if (expected.dev(), expected.ino()) != (actual.dev(), actual.ino()) || bytes != CONTENT {
        return Err(io::Error::other(
            "resolver readback differs from the mediated configuration",
        ));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs as host;
    use std::os::unix::fs::FileExt;

    #[test]
    #[ignore = "the controller's TestRustResolverTargets supplies a path"]
    fn controller_target() {
        let path = std::env::var_os("YOLOCTL_TEST_RESOLVER").unwrap();
        let ok = allowed_target(Path::new(&path), "/workdir/project");
        host::write("rust-result", ok.to_string()).unwrap();
    }

    #[test]
    #[ignore = "the controller's TestRustResolverFiles supplies an image root and a private directory"]
    fn image_resolver() {
        let fault = std::env::var("YOLOCTL_TEST_RESOLVER").unwrap();
        let root = File::open("image").unwrap();
        let private = File::open("private").unwrap();
        let check = || -> io::Result<()> {
            let (_pinned, target) = selected_target(&root, "/workdir/project")?;
            install(&root, &private, &target, |source, path, flags| {
                assert_eq!(
                    flags,
                    MountFlags::RDONLY
                        | MountFlags::NOEXEC
                        | MountFlags::NODEV
                        | MountFlags::NOSUID
                );
                assert_eq!(source.metadata()?.mode() & 0o7777, 0o444);
                assert!(path.starts_with(host::canonicalize("image")?));
                let private_file = Path::new("private/resolv.conf");
                host::remove_file(path)?;
                if fault == "wrong-inode" {
                    host::write(path, CONTENT)?;
                } else {
                    host::hard_link(private_file, path)?;
                    if fault == "changed-bytes" {
                        source.write_all_at(b"x", 0)?;
                    }
                }
                Ok(())
            })
        };
        host::write("rust-result", check().is_ok().to_string()).unwrap();
    }
}
