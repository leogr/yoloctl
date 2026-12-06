use std::env;
use std::ffi::{CString, OsStr, OsString};
use std::fs::{self, File};
use std::io::{self, Write};
use std::os::fd::FromRawFd;
use std::os::unix::ffi::{OsStrExt, OsStringExt};
use std::os::unix::fs::symlink;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};

const NATIVE: &str = "/home/sandbox/.local/share/yoloctl/agy/agy";
const REPORTER: &str = "/usr/local/libexec/yoloctl/agent-statusline-agy";
const OPERATOR: &str = "/opt/yoloctl/helper/skill";

fn bypass(first: Option<&OsStr>) -> bool {
    matches!(
        first.map(OsStrExt::as_bytes),
        Some(b"--help" | b"-h" | b"--version" | b"help" | b"update")
    )
}

fn executable(path: &Path) -> bool {
    CString::new(path.as_os_str().as_bytes())
        .is_ok_and(|path| unsafe { libc::access(path.as_ptr(), libc::X_OK) == 0 })
}

struct PrivateSettings(PathBuf);

impl Drop for PrivateSettings {
    fn drop(&mut self) {
        let _ = fs::remove_file(&self.0);
    }
}

fn seed_settings(state: &Path, reporter: &Path) -> io::Result<()> {
    let template = state.join(".settings-XXXXXX");
    let mut name = CString::new(template.as_os_str().as_bytes())?.into_bytes_with_nul();
    // mkstemp creates a unique sibling with private permissions.
    let fd = unsafe { libc::mkstemp(name.as_mut_ptr().cast()) };
    if fd < 0 {
        return Err(io::Error::last_os_error());
    }
    name.pop();
    let temp = PrivateSettings(PathBuf::from(OsString::from_vec(name)));
    let mut file = unsafe { File::from_raw_fd(fd) };
    write!(
        file,
        r#"{{"enableTelemetry":false,"enableTerminalSandbox":false"#
    )?;
    if executable(reporter) {
        write!(
            file,
            r#","statusLine":{{"type":"command","command":"{REPORTER}","stack_with_default":true}}"#
        )?;
    }
    file.write_all(b"}\n")?;
    file.sync_all()?;
    match fs::hard_link(&temp.0, state.join("settings.json")) {
        Err(err) if err.kind() == io::ErrorKind::AlreadyExists => Ok(()),
        result => result,
    }
}

fn points_to(link: &Path, source: &Path) -> io::Result<bool> {
    match fs::read_link(link) {
        Ok(target) => Ok(target.as_os_str() == source.as_os_str()),
        Err(err)
            if err.kind() == io::ErrorKind::NotFound
                || err.raw_os_error() == Some(libc::EINVAL) =>
        {
            Ok(false)
        }
        Err(err) => Err(err),
    }
}

fn link_operator(state: &Path, source: &Path) -> io::Result<()> {
    if !source.join("SKILL.md").is_file() {
        return Ok(());
    }
    let skills = state.join("skills");
    fs::create_dir_all(&skills)?;
    let link = skills.join("yolo-space-operator");
    match symlink(source, &link) {
        Err(err) if err.kind() == io::ErrorKind::AlreadyExists => {}
        result => result?,
    }
    let old = skills.join("yolo-box-operator");
    if points_to(&link, source)? && points_to(&old, source)? {
        match fs::remove_file(old) {
            Err(err) if err.kind() == io::ErrorKind::NotFound => {}
            result => result?,
        }
    }
    Ok(())
}

fn prepare(home: &Path, reporter: &Path, operator: &Path) -> io::Result<()> {
    let state = home.join(".gemini/antigravity-cli");
    fs::create_dir_all(&state)?;
    seed_settings(&state, reporter)?;
    link_operator(&state, operator)
}

fn launch(args: &[OsString]) -> io::Result<()> {
    if !bypass(args.first().map(OsString::as_os_str)) {
        let home = env::home_dir().ok_or_else(|| io::Error::other("cannot find account home"))?;
        prepare(&home, Path::new(REPORTER), Path::new(OPERATOR))?;
    }
    Err(Command::new(NATIVE)
        .arg0("agy")
        .args(args)
        .env("AGY_CLI_DISABLE_AUTO_UPDATE", "true")
        .exec())
}

fn main() -> ExitCode {
    let args: Vec<_> = env::args_os().skip(1).collect();
    if let Err(err) = launch(&args) {
        eprintln!("agy launcher: {err}");
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::fs::PermissionsExt;
    use std::thread;

    struct TestHome(PathBuf);

    impl TestHome {
        fn new() -> Self {
            let path = env::temp_dir().join("agy-launch-XXXXXX");
            let mut name = CString::new(path.as_os_str().as_bytes())
                .unwrap()
                .into_bytes_with_nul();
            assert!(!unsafe { libc::mkdtemp(name.as_mut_ptr().cast()) }.is_null());
            name.pop();
            Self(PathBuf::from(OsString::from_vec(name)))
        }

        fn state(&self) -> PathBuf {
            self.0.join(".gemini/antigravity-cli")
        }
    }

    impl Drop for TestHome {
        fn drop(&mut self) {
            fs::remove_dir_all(&self.0).unwrap();
        }
    }

    #[test]
    fn only_first_help_or_maintenance_argument_bypasses_setup() {
        for arg in ["--help", "-h", "--version", "help", "update"] {
            assert!(bypass(Some(OsStr::new(arg))));
        }
        assert!(!bypass(None));
        assert!(!bypass(Some(OsStr::new("--sandbox=false"))));
        assert!(!bypass(Some(OsStr::from_bytes(b"update\xff"))));
    }

    #[test]
    fn concurrent_seed_publishes_one_complete_settings_file() {
        let home = TestHome::new();
        let reporter = home.0.join("reporter");
        let operator = home.0.join("operator");
        thread::scope(|scope| {
            for _ in 0..8 {
                scope.spawn(|| prepare(&home.0, &reporter, &operator).unwrap());
            }
        });
        let settings = home.state().join("settings.json");
        assert_eq!(
            fs::read_to_string(&settings).unwrap(),
            "{\"enableTelemetry\":false,\"enableTerminalSandbox\":false}\n"
        );
        assert_eq!(
            fs::metadata(&settings).unwrap().permissions().mode() & 0o777,
            0o600
        );
        assert_eq!(fs::read_dir(home.state()).unwrap().count(), 1);
        let existing = b"{\"statusLine\":{\"command\":\"custom\"},\"modelProvider\":\"gemini\"}";
        fs::write(&settings, existing).unwrap();
        fs::write(&reporter, "").unwrap();
        fs::set_permissions(&reporter, fs::Permissions::from_mode(0o700)).unwrap();
        prepare(&home.0, &reporter, &operator).unwrap();
        assert_eq!(fs::read(settings).unwrap(), existing);
    }

    #[test]
    fn new_settings_name_the_installed_reporter() {
        let home = TestHome::new();
        let reporter = home.0.join("reporter");
        fs::write(&reporter, "").unwrap();
        fs::set_permissions(&reporter, fs::Permissions::from_mode(0o700)).unwrap();
        prepare(&home.0, &reporter, &home.0.join("operator")).unwrap();
        assert_eq!(
            fs::read_to_string(home.state().join("settings.json")).unwrap(),
            concat!(
                r#"{"enableTelemetry":false,"enableTerminalSandbox":false,"statusLine":{"type":"command","command":"/usr/local/libexec/yoloctl/agent-statusline-agy","stack_with_default":true}}"#,
                "\n"
            )
        );
    }

    #[test]
    fn operator_rename_only_removes_the_managed_old_link() {
        let home = TestHome::new();
        let source = home.0.join("helper");
        let state = home.state();
        let skills = state.join("skills");
        let new = skills.join("yolo-space-operator");
        let old = skills.join("yolo-box-operator");
        fs::create_dir(&source).unwrap();
        link_operator(&state, &source).unwrap();
        assert!(!skills.exists());
        fs::write(source.join("SKILL.md"), "# Operator").unwrap();
        fs::create_dir_all(&new).unwrap();
        symlink(&source, &old).unwrap();
        link_operator(&state, &source).unwrap();
        assert!(new.is_dir());
        assert_eq!(fs::read_link(&old).unwrap(), source);
        fs::remove_dir(&new).unwrap();
        link_operator(&state, &source).unwrap();
        assert_eq!(fs::read_link(&new).unwrap(), source);
        assert!(!old.is_symlink());
        symlink("local-skill", &old).unwrap();
        link_operator(&state, &source).unwrap();
        assert_eq!(fs::read_link(&old).unwrap(), Path::new("local-skill"));
    }
}
