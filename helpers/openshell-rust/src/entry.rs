//! Argument routing and diagnostics for the private helper. The Linux entry
//! supplies kernel identities and actual process arguments including argv[0].
use crate::fs::clean_absolute;
use crate::wire::lower_hex;
use std::ffi::OsStr;
use std::os::unix::ffi::{OsStrExt, OsStringExt};

pub const BINARY: &[u8] = b"/opt/yoloctl/openshell-helper/yoloctl-openshell-helper";
pub const COMMAND: &[u8] = b"openshell-runtime-internal";
pub const PROJECTION: &[u8] = b"/opt/yoloctl/openshell-helper";
pub const PROTOCOL: &[u8] = b"2";

fn fixed_role(argv: &[Vec<u8>]) -> Result<&[Vec<u8>], String> {
    if argv.len() < 3 || argv[1] != COMMAND {
        return Err("OpenShell helper requires its fixed private runtime role".into());
    }
    Ok(&argv[2..])
}

/// Dispatch a newly executed helper. Only the qualified PID 1 role returns
/// successfully. A private role either replaces the process or returns an
/// error that the command must treat as terminal.
///
/// # Safety
/// Call only at fresh process entry, before opening files or starting threads.
/// FDs 3–6 in a private child belong exclusively to the inherited handoff.
pub unsafe fn enter(
    compiled_section: &[u8],
) -> Result<(Launch, crate::qualification::Qualified), String> {
    let argv: Vec<_> = std::env::args_os().map(OsStringExt::into_vec).collect();
    let (role, launch) = projected(
        fixed_role(&argv)?,
        unsafe { libc::getpid() },
        unsafe { libc::geteuid() },
        unsafe { libc::getegid() },
        crate::parent::verify,
    )?;
    let release = crate::qualification::Qualified::projected(&launch, compiled_section)?;
    if role == Role::Runtime {
        return Ok((launch, release));
    }
    let handoff = unsafe { crate::handoff::read_inherited(role, &launch, &release) }?;
    match handoff.exec()? {}
}

#[derive(Default, PartialEq, Eq)]
pub struct Launch {
    pub protocol: Vec<u8>,
    pub workdir: Vec<u8>,
    pub qualification: String,
    pub helper_sha256: String,
    pub incarnation: String,
}

fn contains_control(text: &[u8]) -> bool {
    text.utf8_chunks()
        .any(|chunk| chunk.valid().chars().any(char::is_control))
}

impl Launch {
    pub fn from_flags(args: &[Vec<u8>]) -> Result<Self, String> {
        let mut launch = Self::default();
        let mut seen = std::collections::BTreeSet::new();
        for pair in args.chunks(2) {
            if pair.len() != 2 || !seen.insert(pair[0].as_slice()) {
                return Err("incomplete or duplicate OpenShell helper argument".into());
            }
            let v = &pair[1];
            // Identities must be lower-case ASCII hex. Invalid UTF-8 cannot turn into a valid identity.
            match pair[0].as_slice() {
                b"--protocol" => launch.protocol = v.clone(),
                b"--workdir" => launch.workdir = v.clone(),
                b"--qualification" => {
                    launch.qualification = String::from_utf8_lossy(v).into_owned()
                }
                b"--helper-sha256" => {
                    launch.helper_sha256 = String::from_utf8_lossy(v).into_owned()
                }
                b"--incarnation" => launch.incarnation = String::from_utf8_lossy(v).into_owned(),
                flag => {
                    return Err(format!(
                        "unknown OpenShell helper argument {:?}",
                        OsStr::from_bytes(flag)
                    ));
                }
            }
        }
        launch.validate()?;
        Ok(launch)
    }

    pub fn validate(&self) -> Result<(), String> {
        if self.protocol.is_empty()
            || self.protocol.len() > 16
            || !self.protocol.iter().all(u8::is_ascii_digit)
        {
            return Err("invalid OpenShell helper protocol".into());
        }
        if self.workdir == b"/" || !clean_absolute(&self.workdir) || contains_control(&self.workdir)
        {
            return Err("OpenShell helper requires its explicit real workdir".into());
        }
        if !lower_hex(&self.qualification, 32)
            || !lower_hex(&self.helper_sha256, 32)
            || !lower_hex(&self.incarnation, 16)
        {
            return Err(
                "OpenShell helper requires exact qualification, binary and incarnation identities"
                    .into(),
            );
        }
        Ok(())
    }

    pub fn argv(&self) -> Result<Vec<&[u8]>, String> {
        self.validate()?;
        Ok(vec![
            BINARY,
            COMMAND,
            b"runtime",
            b"--protocol",
            &self.protocol,
            b"--workdir",
            &self.workdir,
            b"--qualification",
            self.qualification.as_bytes(),
            b"--helper-sha256",
            self.helper_sha256.as_bytes(),
            b"--incarnation",
            self.incarnation.as_bytes(),
        ])
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Role {
    Runtime,
    Supervisor,
    Boundary,
}

impl Role {
    pub fn name(self) -> &'static str {
        match self {
            Self::Runtime => "runtime",
            Self::Supervisor => "supervisor",
            Self::Boundary => "boundary",
        }
    }
}

fn projected(
    args: &[Vec<u8>],
    pid: i32,
    uid: u32,
    gid: u32,
    verify_parent: impl FnOnce(&Launch) -> Result<(), String>,
) -> Result<(Role, Launch), String> {
    if args.is_empty() || uid != 0 || gid != 0 {
        return Err("missing root private helper role".into());
    }
    let role = match args[0].as_slice() {
        b"runtime" => {
            if pid != 1 {
                return Err("runtime helper must be container PID 1".into());
            }
            Role::Runtime
        }
        b"supervisor" => Role::Supervisor,
        b"boundary" => Role::Boundary,
        _ => return Err("invalid private runtime child role".into()),
    };
    let launch = Launch::from_flags(&args[1..])?;
    if role != Role::Runtime {
        verify_parent(&launch)
            .map_err(|e| format!("{} child parent verification: {e}", role.name()))?;
    }
    if launch.protocol != PROTOCOL {
        return Err("helper protocol differs from the compiled contract".into());
    }
    Ok((role, launch))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn missing_fixed_role() {
        assert!(fixed_role(&[]).is_err());
        let mut call = vec![BINARY.to_vec(), COMMAND.to_vec(), b"runtime".to_vec()];
        assert_eq!(fixed_role(&call).unwrap(), &call[2..]);
        call[1] = b"other".to_vec();
        assert!(fixed_role(&call).is_err());
    }
    #[test]
    fn role_and_parent_checks_precede_protocol_qualification() {
        let original = Launch {
            protocol: b"2".to_vec(),
            workdir: b"/workdir/\xff".to_vec(),
            qualification: "1".repeat(64),
            helper_sha256: "2".repeat(64),
            incarnation: "3".repeat(32),
        };
        let args: Vec<_> = original.argv().unwrap()[2..]
            .iter()
            .map(|s| s.to_vec())
            .collect();
        let (role, launch) =
            projected(&args, 1, 0, 0, |_| panic!("runtime has no private parent")).unwrap();
        assert_eq!(role, Role::Runtime);
        assert!(original == launch);
        assert!(projected(&args, 2, 0, 0, |_| unreachable!()).is_err());
        let mut child = args.clone();
        child[0] = b"boundary".to_vec();
        let mut checked = false;
        assert!(
            projected(&child, 2, 0, 0, |_| {
                checked = true;
                Err("parent unavailable".into())
            })
            .is_err()
        );
        assert!(checked);
        child[2] = b"1".to_vec();
        assert!(projected(&child, 2, 0, 0, |_| Ok(())).is_err());
    }
}
