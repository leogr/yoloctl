//! Confined launcher for one human chat view's AIRC client.
//!
//! argv: the AIRC binary, the published client config, this connection's
//! nickname and its mode: `join`, or `take-over`, which alone enables AIRC's
//! same-account regain (closing this account's other session holding the
//! nickname); then, only when the client's feature probe lists it,
//! `system-messages`, which adds the client's typed SYSTEM opt-in.
//!
//! The published configuration is copied, with only the nickname replaced,
//! into an unlinked private file that the client inherits, so nothing is left
//! after it exits. Relative paths resolve against the published file's
//! directory, as AIRC itself resolves them. The token file is never opened and
//! no configuration byte is printed. A refusal exits 2 with one fixed line.

use std::env;
use std::ffi::{CString, OsStr, OsString};
use std::fs::{self, File, OpenOptions};
use std::io::{self, Read, Write};
use std::os::fd::{AsRawFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Component, Path, PathBuf};
use std::process::exit;

const KEYS: [&str; 6] = ["unix", "artifact_unix", "account", "nick", "token_file", "channels"];
const REQUIRED: [&str; 3] = ["account", "nick", "token_file"];
const PATHS: [&str; 3] = ["unix", "artifact_unix", "token_file"];
const LIMIT: usize = 64 << 10;
const PRIVATE_DIR: &str = "/tmp";

fn fail(reason: &str) -> ! {
    let _ = writeln!(io::stderr(), "managed chat client configuration: {reason}");
    exit(2)
}

fn valid_nick(nick: &str) -> bool {
    !nick.is_empty()
        && nick.len() <= 24
        && nick.bytes().enumerate().all(|(i, c)| {
            c.is_ascii_alphabetic() || c == b'_' || i > 0 && (c.is_ascii_digit() || c == b'-')
        })
}

fn printable(value: &toml::Value) -> bool {
    value
        .as_str()
        .is_some_and(|text| !text.is_empty() && text.bytes().all(|c| (b' '..=b'~').contains(&c)))
}

fn published(source: &Path) -> toml::Table {
    let file = OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK)
        .open(source)
        .unwrap_or_else(|_| fail("the published file is unavailable"));
    let regular = file.metadata().is_ok_and(|info| info.file_type().is_file());
    if !regular {
        fail("the published file is not a regular file");
    }
    let mut raw = Vec::new();
    if file.take(LIMIT as u64 + 1).read_to_end(&mut raw).is_err() {
        fail("the published file is unavailable");
    }
    if raw.len() > LIMIT {
        fail("the published file exceeds its bound");
    }
    std::str::from_utf8(&raw)
        .ok()
        .and_then(|text| text.parse::<toml::Table>().ok())
        .unwrap_or_else(|| fail("the published file is not valid TOML"))
}

fn checked(config: &toml::Table, what: &str) {
    for key in KEYS {
        let Some(value) = config.get(key) else { continue };
        let valid = if key == "channels" {
            value.as_array().is_some_and(|items| items.iter().all(printable))
        } else {
            printable(value)
        };
        if !valid {
            fail(&format!("{what} has an unexpected {key}"));
        }
    }
}

/// The published file's directory, lexically: `.` and `..` are resolved
/// without following links, as AIRC resolves the file's relative paths.
fn published_dir(source: &Path) -> PathBuf {
    let absolute = if source.is_absolute() {
        source.to_path_buf()
    } else {
        env::current_dir()
            .unwrap_or_else(|_| fail("the published file is unavailable"))
            .join(source)
    };
    let mut parts: Vec<&OsStr> = Vec::new();
    for component in absolute.components() {
        match component {
            Component::Normal(part) => parts.push(part),
            Component::ParentDir => {
                parts.pop();
            }
            _ => {}
        }
    }
    parts.pop();
    parts.into_iter().fold(PathBuf::from("/"), |dir, part| dir.join(part))
}

fn quote(out: &mut String, text: &str) {
    out.push('"');
    for c in text.chars() {
        if c == '"' || c == '\\' {
            out.push('\\');
        }
        out.push(c);
    }
    out.push('"');
}

/// The private copy: the six known keys in a fixed order, as TOML basic
/// strings (every value is printable ASCII), plus regain for take-over only.
fn derive(source: &Path, nick: &str, regain: bool) -> Vec<u8> {
    let mut config = published(source);
    if !config.keys().all(|key| KEYS.contains(&key.as_str()))
        || !REQUIRED.iter().all(|key| config.contains_key(*key))
    {
        fail("the published file has unexpected fields");
    }
    checked(&config, "the published file");
    let base = published_dir(source);
    for key in PATHS {
        let Some(value) = config.get_mut(key) else { continue };
        let joined = base.join(value.as_str().unwrap_or_default());
        match joined.into_os_string().into_string() {
            Ok(path) => *value = toml::Value::String(path),
            Err(_) => fail(&format!("the private copy has an unexpected {key}")),
        }
    }
    config.insert("nick".into(), toml::Value::String(nick.into()));
    checked(&config, "the private copy");
    let mut out = String::new();
    for key in KEYS {
        let Some(value) = config.get(key) else { continue };
        out.push_str(key);
        out.push_str(" = ");
        if let Some(items) = value.as_array() {
            out.push('[');
            for (i, item) in items.iter().enumerate() {
                if i > 0 {
                    out.push_str(", ");
                }
                quote(&mut out, item.as_str().unwrap_or_default());
            }
            out.push(']');
        } else {
            quote(&mut out, value.as_str().unwrap_or_default());
        }
        out.push('\n');
    }
    if regain {
        out.push_str("regain = true\n");
    }
    out.into_bytes()
}

/// Some container overlay filesystems do not support O_TMPFILE. The fallback
/// creates an owner-only file exclusively and unlinks it before any
/// configuration byte is written, so those bytes never have a pathname.
fn exclusive_unlinked(dir: &Path) -> io::Result<File> {
    for _ in 0..100 {
        let mut random = [0u8; 8];
        let got = unsafe { libc::getrandom(random.as_mut_ptr().cast(), random.len(), 0) };
        if got != random.len() as isize {
            return Err(io::Error::last_os_error());
        }
        let name = dir.join(format!("tmp{:016x}", u64::from_ne_bytes(random)));
        let file = match OpenOptions::new()
            .read(true)
            .write(true)
            .create_new(true)
            .mode(0o600)
            .custom_flags(libc::O_NOFOLLOW)
            .open(&name)
        {
            Ok(file) => file,
            Err(err) if err.kind() == io::ErrorKind::AlreadyExists => continue,
            Err(err) => return Err(err),
        };
        fs::remove_file(&name)?;
        return Ok(file);
    }
    Err(io::ErrorKind::AlreadyExists.into())
}

fn private_copy(dir: &Path, data: &[u8]) -> io::Result<OwnedFd> {
    let anonymous = OpenOptions::new()
        .read(true)
        .write(true)
        .mode(0o600)
        .custom_flags(libc::O_TMPFILE | libc::O_EXCL)
        .open(dir);
    let mut file = match anonymous {
        Ok(file) => file,
        Err(_) => exclusive_unlinked(dir)?,
    };
    file.write_all(data)?;
    Ok(file.into())
}

fn exec_client(client: &OsStr, config: OwnedFd, system: bool) -> ! {
    let fd = config.as_raw_fd();
    let flags = unsafe { libc::fcntl(fd, libc::F_GETFD) };
    if flags < 0 || unsafe { libc::fcntl(fd, libc::F_SETFD, flags & !libc::FD_CLOEXEC) } < 0 {
        fail("an anonymous private configuration is unavailable");
    }
    let Ok(path) = CString::new(client.as_bytes()) else {
        fail("the AIRC client could not start")
    };
    let mut argv = vec![
        path.clone(),
        c"--config".into(),
        CString::new(format!("/proc/self/fd/{fd}")).unwrap_or_default(),
        c"--jsonl".into(),
        c"2".into(),
    ];
    if system {
        argv.push(c"--system-messages".into());
    }
    let mut pointers: Vec<*const libc::c_char> = argv.iter().map(|arg| arg.as_ptr()).collect();
    pointers.push(std::ptr::null());
    unsafe { libc::execv(path.as_ptr(), pointers.as_ptr()) };
    fail("the AIRC client could not start")
}

fn main() {
    let args: Vec<OsString> = env::args_os().skip(1).collect();
    if args.len() != 4 && args.len() != 5 {
        fail("expected the client, published file, nickname, mode and one optional opt-in");
    }
    let system = args.len() == 5;
    if system && args[4] != "system-messages" {
        fail("invalid connection opt-in");
    }
    let Some(nick) = args[2].to_str().filter(|nick| valid_nick(nick)) else {
        fail("invalid connection nickname")
    };
    let regain = match args[3].to_str() {
        Some("join") => false,
        Some("take-over") => true,
        _ => fail("invalid connection mode"),
    };
    let data = derive(Path::new(&args[1]), nick, regain);
    let config = private_copy(Path::new(PRIVATE_DIR), &data)
        .unwrap_or_else(|_| fail("an anonymous private configuration is unavailable"));
    exec_client(&args[0], config, system);
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::fs::{MetadataExt, PermissionsExt};

    fn table(text: &str) -> toml::Table {
        text.parse().unwrap()
    }

    #[test]
    fn nicknames_follow_the_connection_rule() {
        for nick in ["leogr", "leogr-ab2cd", "_x", "a1", &"a".repeat(24)] {
            assert!(valid_nick(nick), "{nick}");
        }
        for nick in ["", "1abc", "-abc", "leo gr", "léo", &"a".repeat(25)] {
            assert!(!valid_nick(nick), "{nick}");
        }
    }

    #[test]
    fn values_must_be_printable_ascii_strings() {
        let config = table("a = 'x y~'\nb = ''\nc = \"t\\u0007\"\nd = 7\ne = 'é'\n");
        assert!(printable(&config["a"]));
        for key in ["b", "c", "d", "e"] {
            assert!(!printable(&config[key]), "{key}");
        }
    }

    #[test]
    fn the_directory_is_resolved_lexically() {
        assert_eq!(published_dir(Path::new("/run/chat/client.toml")), Path::new("/run/chat"));
        assert_eq!(published_dir(Path::new("/run/./x/../chat//client.toml")), Path::new("/run/chat"));
        assert_eq!(published_dir(Path::new("/client.toml")), Path::new("/"));
        let relative = published_dir(Path::new("chat/client.toml"));
        assert_eq!(relative, env::current_dir().unwrap().join("chat"));
    }

    #[test]
    fn quoting_keeps_a_toml_basic_string() {
        let mut out = String::new();
        quote(&mut out, r#"a"b\c"#);
        assert_eq!(out, r#""a\"b\\c""#);
        let parsed = table(&format!("v = {out}\n"));
        assert_eq!(parsed["v"].as_str(), Some(r#"a"b\c"#));
    }

    #[test]
    fn the_private_copy_is_unlinked_and_owner_only_before_any_byte() {
        let dir = env::temp_dir().join(format!("chat-launch-test-{}", std::process::id()));
        fs::create_dir_all(&dir).unwrap();
        let file = File::from(private_copy(&dir, b"nick = \"x\"\n").unwrap());
        let info = file.metadata().unwrap();
        assert_eq!((info.nlink(), info.len(), info.permissions().mode() & 0o777), (0, 11, 0o600));
        let fallback = exclusive_unlinked(&dir).unwrap();
        let info = fallback.metadata().unwrap();
        assert_eq!((info.nlink(), info.len(), info.permissions().mode() & 0o777), (0, 0, 0o600));
        assert_eq!(fs::read_dir(&dir).unwrap().count(), 0, "the fallback left a pathname");
        fs::remove_dir(&dir).unwrap();
    }
}
