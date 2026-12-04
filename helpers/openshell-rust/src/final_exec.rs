//! Terminal handoff from a verified private child to its qualified executable.
use crate::{entry::Role, environment, handoff::Handoff, privileges, record::Config};
use std::convert::Infallible;
use std::ffi::{CStr, CString};
use std::io;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;

const SUPERVISOR: &str = "/.openshell/runtime/openshell-supervisor";
const BOUNDARY: &str = "/.openshell/runtime/openshell-sandbox";
const LAUNCHER: &str = include_str!("../launcher/launcher.sh");

impl Handoff {
    /// Call once at private process entry. The caller exits on any error,
    /// including one after a partial namespace or credential transition.
    pub fn exec(self) -> Result<Infallible, String> {
        let prepared = self.prepare_child();
        prepared.and(self.sources.close())?;
        prepare_exec_context().map_err(|e| e.to_string())?;
        let command = Command::for_role(
            self.role,
            &self.payload.record.launch,
            &self.payload.boundary_env,
            Path::metadata,
        )?;
        if self.role == Role::Supervisor {
            privileges::drop_supervisor().map_err(|e| e.to_string())?;
        }
        Err(command.exec_at(&command.argv[0]).to_string())
    }
}

fn prepare_exec_context() -> io::Result<()> {
    if unsafe {
        libc::syscall(
            libc::SYS_close_range,
            3u32,
            u32::MAX,
            libc::CLOSE_RANGE_CLOEXEC,
        )
    } < 0
    {
        return Err(io::Error::last_os_error());
    }
    std::env::set_current_dir("/")
}

fn launcher_shell(
    stat: impl Fn(&Path) -> io::Result<std::fs::Metadata>,
) -> Result<&'static [&'static str], String> {
    for shell in [
        &["/bin/bash", "--posix", "-c"][..],
        &["/usr/bin/bash", "--posix", "-c"],
        &["/bin/sh", "-c"],
    ] {
        if stat(Path::new(shell[0]))
            .is_ok_and(|s| s.is_file() && s.permissions().mode() & 0o111 != 0)
        {
            return Ok(shell);
        }
    }
    Err("no executable launcher shell in image".into())
}

struct Command {
    argv: Vec<CString>,
    env: Vec<CString>,
}

fn strings(items: impl IntoIterator<Item = impl AsRef<[u8]>>) -> Result<Vec<CString>, String> {
    items
        .into_iter()
        .map(|s| CString::new(s.as_ref()).map_err(|e| e.to_string()))
        .collect()
}

impl Command {
    fn for_role(
        role: Role,
        config: &Config,
        image_env: &[Vec<u8>],
        stat: impl Fn(&Path) -> io::Result<std::fs::Metadata>,
    ) -> Result<Self, String> {
        config.validate()?;
        match role {
            Role::Boundary => {
                let uid = config.uid.to_string();
                let gid = config.gid.to_string();
                let mut args = vec![BOUNDARY, "launch-capability-free"];
                if config.unconfined_network {
                    args.push("--unmediated-network");
                }
                args.extend([
                    uid.as_str(),
                    gid.as_str(),
                    "/.openshell/channel/sandbox/bootstrap.json",
                ]);
                Ok(Self {
                    argv: strings(args)?,
                    env: strings(environment::boundary(image_env)?)?,
                })
            }
            Role::Supervisor => {
                let mut args = vec![
                    SUPERVISOR,
                    "--backend-descriptor-file",
                    "/.openshell/supervisor/config/runtime-descriptor.json",
                    "--auth-bundle-file",
                    "/.openshell/supervisor/config/auth.json",
                    "--sandbox-id",
                    &config.binding.box_name,
                    "--policy-rules",
                    "/.openshell/supervisor/config/sandbox-policy.rego",
                    "--policy-data",
                    "/.openshell/supervisor/config/policy.yaml",
                    "--workdir",
                    &config.workdir,
                    "--ssh-socket-path",
                    "/.openshell/supervisor/run/ssh/ssh.sock",
                    "--health-socket-path",
                    "/.openshell/supervisor/run/ready.sock",
                    "--log-level",
                    "info",
                ];
                if config.workspace_read_only {
                    args.push("--workspace-read-only");
                }
                if config.main_launcher {
                    let shell = launcher_shell(stat)?;
                    args.extend([
                        "-i",
                        "--main-exit-marker",
                        "/.openshell/supervisor/run/main-exit",
                        "--",
                    ]);
                    args.extend_from_slice(shell);
                    args.extend([LAUNCHER, shell[0]]);
                } else {
                    args.extend(["--", "sleep", "infinity"]);
                }
                Ok(Self {
                    argv: strings(args)?,
                    env: strings(environment::SUPERVISOR)?,
                })
            }
            Role::Runtime => Err("expected a private child role".into()),
        }
    }

    fn exec_at(&self, binary: &CStr) -> io::Error {
        fn pointers(strings: &[CString]) -> Vec<*const libc::c_char> {
            strings
                .iter()
                .map(|s| s.as_ptr())
                .chain(std::iter::once(std::ptr::null()))
                .collect()
        }
        let argv = pointers(&self.argv);
        let env = pointers(&self.env);
        unsafe { libc::execve(binary.as_ptr(), argv.as_ptr(), env.as_ptr()) };
        io::Error::last_os_error()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::ffi::OsStrExt;
    use std::{
        env,
        fs::{self, File},
        os::fd::AsRawFd,
    };

    #[test]
    #[ignore = "the controller's TestRustFinalExec supplies an image, launch and observation binary"]
    fn controller_exec() {
        let config = crate::json::decode(&fs::read("launch.json").unwrap()).unwrap();
        let image_env: Vec<String> =
            serde_json::from_slice(&fs::read("env.json").unwrap()).unwrap();
        let image_env: Vec<_> = image_env.into_iter().map(String::into_bytes).collect();
        let role = match env::var("YOLOCTL_TEST_ROLE").unwrap().as_str() {
            "boundary" => Role::Boundary,
            "supervisor" => Role::Supervisor,
            _ => Role::Runtime,
        };
        let Ok(cmd) = Command::for_role(role, &config, &image_env, |name| {
            Path::new("image")
                .join(name.strip_prefix("/").unwrap())
                .metadata()
        }) else {
            fs::write("rust-result", "null").unwrap();
            return;
        };
        let observer =
            CString::new(env::var_os("YOLOCTL_RUST_SPAWN_TEST").unwrap().as_bytes()).unwrap();
        let report = File::create("rust-result").unwrap();
        assert_eq!(unsafe { libc::dup2(report.as_raw_fd(), 1) }, 1);
        // Keep a previously inheritable descriptor alive until exec; the
        // observation binary reports exactly what arrived on the other side.
        assert_eq!(
            unsafe { libc::fcntl(report.as_raw_fd(), libc::F_SETFD, 0) },
            0
        );
        prepare_exec_context().unwrap();
        panic!("fixture exec failed: {}", cmd.exec_at(&observer))
    }
}
