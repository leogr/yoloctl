use crate::fs::{clean_absolute, directory, filesystem, open_at, read_bounded};
use std::collections::{HashMap, HashSet};
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::fs::MetadataExt;

pub const HELPER: &[u8] = b"/opt/yoloctl/openshell-helper";
pub const ARTIFACTS: &[u8] = b"/.openshell/runtime";
pub const NATIVE: &[u8] = b"/.openshell/native";

pub struct Mount {
    id: u64,
    point: Vec<u8>,
    read_only: bool,
}

/// Linux separates procfs fields with ASCII spaces and tabs. A mount path
/// may contain arbitrary non-ASCII bytes, including UTF-8 whitespace.
pub fn fields(raw: &[u8]) -> Vec<&[u8]> {
    raw.split(|b| matches!(b, b' ' | b'\t'))
        .filter(|field| !field.is_empty())
        .collect()
}

fn decode_point(encoded: &[u8]) -> Result<Vec<u8>, String> {
    let mut point = Vec::new();
    let mut i = 0;
    while i < encoded.len() {
        if encoded[i] != b'\\' {
            point.push(encoded[i]);
            i += 1;
            continue;
        }
        let escape = encoded
            .get(i + 1..i + 4)
            .ok_or("truncated mountinfo escape")?;
        point.push(match escape {
            b"040" => b' ',
            b"011" => b'\t',
            b"012" => b'\n',
            b"134" => b'\\',
            _ => return Err("invalid mountinfo escape".into()),
        });
        i += 4;
    }
    if !clean_absolute(&point) {
        return Err("invalid mountinfo target".into());
    }
    Ok(point)
}

pub fn parse(raw: &[u8]) -> Result<Vec<Mount>, String> {
    if raw.is_empty() || raw.len() > 4 << 20 || raw.contains(&0) {
        return Err("missing or unbounded runtime mountinfo".into());
    }
    let mut mounts = Vec::new();
    let mut seen = HashSet::new();
    for bytes in raw.split_inclusive(|b| *b == b'\n') {
        let line = bytes.strip_suffix(b"\n").unwrap_or(bytes);
        if line.len() >= 64 << 10 {
            return Err("mountinfo line exceeds 64 KiB".into());
        }
        let f = fields(line);
        if f.len() < 10 {
            return Err("incomplete runtime mountinfo".into());
        }
        let id = std::str::from_utf8(f[0])
            .ok()
            .filter(|s| s.bytes().all(|c| c.is_ascii_digit()))
            .and_then(|s| s.parse::<u64>().ok())
            .unwrap_or(0);
        if id == 0 || !seen.insert(id) {
            return Err("invalid or repeated runtime mount ID".into());
        }
        let separator = f
            .iter()
            .enumerate()
            .skip(6)
            .find(|(_, s)| **s == b"-")
            .map(|(i, _)| i);
        if separator != Some(f.len() - 4) {
            return Err("invalid runtime mountinfo separator".into());
        }
        let point = decode_point(f[4])?;
        let mut ro = false;
        let mut rw = false;
        for flag in f[5].split(|b| *b == b',') {
            ro |= flag == b"ro";
            rw |= flag == b"rw";
        }
        if ro == rw {
            return Err("ambiguous runtime mount write mode".into());
        }
        mounts.push(Mount {
            id,
            point,
            read_only: ro,
        });
        if mounts.len() > 16384 {
            return Err("runtime mount inventory exceeds bound".into());
        }
    }
    if mounts.is_empty() {
        return Err("empty runtime mount inventory".into());
    }
    Ok(mounts)
}

pub fn validate(
    workdir: &[u8],
    read_only: bool,
    mounts: &[Mount],
    selected: &HashMap<&[u8], u64>,
) -> Result<(), String> {
    let want = HashMap::from([
        (HELPER, true),
        (ARTIFACTS, true),
        (NATIVE, false),
        (workdir, read_only),
    ]);
    if want.len() != 4 || selected.len() != 4 {
        return Err("runtime mount selection overlaps infrastructure".into());
    }
    for (name, expected_ro) in want {
        let id = selected
            .get(name)
            .filter(|id| **id != 0)
            .ok_or("runtime projection lacks its opened mount identity")?;
        let mut matching = mounts.iter().filter(|mount| mount.id == *id);
        let mount = matching
            .next()
            .ok_or("opened runtime projection is absent from kernel mountinfo")?;
        if matching.next().is_some() || mount.point != name || mount.read_only != expected_ro {
            return Err(format!(
                "runtime mount {} has the wrong identity, target or write mode",
                String::from_utf8_lossy(name)
            ));
        }
    }
    for mount in mounts {
        for protected in [HELPER, ARTIFACTS, NATIVE] {
            if mount
                .point
                .strip_prefix(protected)
                .is_some_and(|s| s.starts_with(b"/"))
            {
                return Err("runtime infrastructure contains an unexpected nested mount".into());
            }
        }
    }
    Ok(())
}

/// The caller has validated the launch record before observing any mount.
pub fn verify(workdir: &[u8], read_only: bool) -> Result<(), String> {
    if std::process::id() != 1 || unsafe { libc::geteuid() != 0 || libc::getegid() != 0 } {
        return Err("runtime mount verification requires the container's root PID 1".into());
    }
    let proc = std::fs::OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC)
        .open("/proc")
        .map_err(|e| e.to_string())?;
    if !filesystem(proc.as_fd()).is_ok_and(|s| s.f_type as u64 == libc::PROC_SUPER_MAGIC as u64) {
        return Err("runtime mount verification requires genuine procfs".into());
    }
    let info = open_at(
        proc.as_fd(),
        c"thread-self/mountinfo",
        libc::O_RDONLY | libc::O_CLOEXEC,
    )?;
    if !filesystem(info.as_fd()).is_ok_and(|s| s.f_type as u64 == libc::PROC_SUPER_MAGIC as u64) {
        return Err("runtime mountinfo is not a genuine procfs file".into());
    }
    let mounts = parse(&read_bounded(info, 4 << 20)?)?;
    let mut selected = HashMap::new();
    for name in [HELPER, ARTIFACTS, NATIVE, workdir] {
        let infra = name != workdir;
        let file = directory(name, infra)?;
        let st = file.metadata().map_err(|e| e.to_string())?;
        let mut sx = MaybeUninit::uninit();
        let res = unsafe {
            libc::statx(
                file.as_raw_fd(),
                c"".as_ptr(),
                libc::AT_EMPTY_PATH | libc::AT_SYMLINK_NOFOLLOW,
                libc::STATX_MNT_ID,
                sx.as_mut_ptr(),
            )
        };
        if res < 0 {
            return Err(crate::fs::errno());
        }
        let sx = unsafe { sx.assume_init() };
        if sx.stx_mask & libc::STATX_MNT_ID == 0 || sx.stx_mnt_id == 0 {
            return Err("runtime kernel cannot attest the selected mount identity".into());
        }
        if infra && (st.uid() != 0 || st.gid() != 0 || st.mode() & 0o7022 != 0) {
            return Err(
                "runtime infrastructure projection has an untrusted owner or writer".into(),
            );
        }
        if name == NATIVE && st.mode() & 0o7777 != 0o700 {
            return Err("native runtime projection is not root-private".into());
        }
        selected.insert(name, sx.stx_mnt_id);
    }
    validate(workdir, read_only, &mounts, &selected)
}
use std::os::unix::fs::OpenOptionsExt;

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn mountinfo_byte_paths_and_errors() {
        let mounts =
            parse(b"12 1 1:2 / /workdir/a\\040b\\134c/\xff rw,relatime - ext4 /dev/x rw\n")
                .unwrap();
        assert_eq!(mounts[0].point, b"/workdir/a b\\c/\xff");
        for path in [br"/a\040/..".as_slice(), br"/a\04", br"/a\777"] {
            assert!(decode_point(path).is_err());
        }
        assert!(parse(b"12 1 1:2 / /x ro,rw - ext4 /dev/x ro\n").is_err());
    }
    #[test]
    fn validates_opened_id_and_writability_and_rejects_nested_mount() {
        let work: &[u8] = b"/project";
        let names = [HELPER, ARTIFACTS, NATIVE, work];
        let ids = HashMap::from([(HELPER, 1), (ARTIFACTS, 2), (NATIVE, 3), (work, 4)]);
        let mut mounts: Vec<_> = names
            .iter()
            .enumerate()
            .map(|(i, p)| Mount {
                id: i as u64 + 1,
                point: p.to_vec(),
                read_only: i < 2,
            })
            .collect();
        assert!(validate(work, false, &mounts, &ids).is_ok());
        assert!(validate(work, true, &mounts, &ids).is_err());
        mounts.push(Mount {
            id: 5,
            point: [NATIVE, b"/foreign"].concat(),
            read_only: true,
        });
        assert!(validate(work, false, &mounts, &ids).is_err());
    }
}
