//! Single-use generation activation, before PID 1 starts workloads or admits SSH.
use crate::{
    activation::{Key, Namespace},
    exchange::Server,
    fs, json,
    material::Owner,
    mounts,
    packet::Exchange,
    proof::Proof,
    record::Record,
    wire::{random_hex, sha256},
};
use rustix::net::{self, AddressFamily, SocketAddrUnix, SocketFlags, SocketType};
use std::ffi::CStr;
use std::fs::{File, OpenOptions};
use std::io;
use std::mem::{MaybeUninit, size_of};
use std::os::fd::{AsFd, AsRawFd, BorrowedFd, OwnedFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::path::Path;
use std::time::{Duration, Instant};

const SOCKET: &CStr = c"activation.sock";
const DIR_FLAGS: i32 = libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC;
const ALLOWANCE: Duration = Duration::from_secs(120);

fn open_dir(path: &Path) -> Result<File, String> {
    OpenOptions::new()
        .read(true)
        .custom_flags(DIR_FLAGS)
        .open(path)
        .map_err(|e| e.to_string())
}

pub(crate) fn selected_status(root: &Path, record: &Record, owner: Owner) -> Result<File, String> {
    let generation = record.generation_name()?;
    let mut dir = open_dir(root)?;
    fs::private_directory(&dir, owner.0, owner.1)?;
    for part in ["generations", generation, "status"] {
        let part = std::ffi::CString::new(part).map_err(|e| e.to_string())?;
        dir = fs::open_at(dir.as_fd(), &part, libc::O_RDONLY | DIR_FLAGS)?;
        fs::private_directory(&dir, owner.0, owner.1)?;
    }
    Ok(dir)
}

// Read the selected path again at authorization. A removed generation cannot
// complete the exchange using a proof still visible through an old directory FD.
fn read_selected(
    generation: &Path,
    name: &str,
    owner: Owner,
    limit: u64,
) -> Result<Vec<u8>, String> {
    let dir = open_dir(generation)?;
    let status = fs::open_at(dir.as_fd(), c"status", libc::O_RDONLY | DIR_FLAGS)?;
    fs::read_private(&status, name, owner.0, owner.1, limit)
}

pub(crate) fn read_proof(
    generation: &Path,
    record: &Record,
    namespace: Namespace,
    owner: Owner,
) -> Result<(Proof, Vec<u8>), String> {
    let raw = read_selected(generation, "activation.json", owner, 1 << 20)?;
    let proof: Proof = json::decode(&raw)?;
    proof.validate(
        &record.identity(),
        namespace,
        record.launch.unconfined_network,
    )?;
    Ok((proof, raw))
}

fn phase_deadline(caller: Option<Instant>) -> Instant {
    let own = Instant::now() + ALLOWANCE;
    caller.map_or(own, |d| d.min(own))
}

fn accept(wait: &Exchange<'_>) -> Result<OwnedFd, String> {
    loop {
        wait.wait(false)?;
        match net::accept_with(wait.socket, SocketFlags::NONBLOCK | SocketFlags::CLOEXEC) {
            Ok(peer) => return Ok(peer),
            Err(
                rustix::io::Errno::AGAIN | rustix::io::Errno::INTR | rustix::io::Errno::CONNABORTED,
            ) => continue,
            Err(e) => return Err(e.to_string()),
        }
    }
}

fn verify_peer(peer: BorrowedFd<'_>, owner: Owner) -> Result<(), String> {
    // PID may be zero when the native controller is outside the PID namespace.
    let mut cred = MaybeUninit::<libc::ucred>::uninit();
    let mut size = size_of::<libc::ucred>() as libc::socklen_t;
    let ok = unsafe {
        libc::getsockopt(
            peer.as_raw_fd(),
            libc::SOL_SOCKET,
            libc::SO_PEERCRED,
            cred.as_mut_ptr().cast(),
            &mut size,
        )
    };
    if ok < 0 {
        return Err(fs::errno());
    }
    if size as usize != size_of::<libc::ucred>() {
        return Err("incomplete peer credentials".into());
    }
    let cred = unsafe { cred.assume_init() };
    if (cred.uid, cred.gid) != owner {
        return Err("invalid activation peer credentials".into());
    }
    Ok(())
}

pub(crate) fn network_namespace(path: &str) -> Result<(File, Namespace), String> {
    let file = File::open(path).map_err(|e| e.to_string())?;
    if unsafe { libc::ioctl(file.as_raw_fd(), libc::NS_GET_NSTYPE, 0 as libc::c_ulong) }
        != libc::CLONE_NEWNET
    {
        return Err("not a network namespace descriptor".into());
    }
    let st = file.metadata().map_err(|e| e.to_string())?;
    if st.ino() == 0 {
        return Err("missing network namespace identity".into());
    }
    let ns = Namespace {
        device: st.dev(),
        inode: st.ino(),
    };
    Ok((file, ns))
}

fn listener<T>(
    status: &File,
    owner: Owner,
    run: impl FnOnce(BorrowedFd<'_>) -> Result<T, String>,
) -> Result<T, String> {
    match fs::stat_at(status.as_fd(), SOCKET) {
        Err(e) if e.kind() == io::ErrorKind::NotFound => (),
        Err(e) => return Err(e.to_string()),
        Ok(_) => return Err("activation socket already exists".into()),
    }
    let alias = format!("/proc/self/fd/{}/activation.sock", status.as_raw_fd());
    let addr = SocketAddrUnix::new(alias.as_str()).map_err(|e| e.to_string())?;
    let socket = net::socket_with(
        AddressFamily::UNIX,
        SocketType::SEQPACKET,
        SocketFlags::CLOEXEC | SocketFlags::NONBLOCK,
        None,
    )
    .map_err(|e| e.to_string())?;
    net::bind(&socket, &addr).map_err(|e| e.to_string())?;
    let original = fs::stat_at(status.as_fd(), SOCKET).map_err(|e| e.to_string())?;
    let result = (|| {
        // Linux clamps the backlog to its configured somaxconn.
        net::listen(&socket, i32::MAX).map_err(|e| e.to_string())?;
        if unsafe { libc::fchmodat(status.as_raw_fd(), SOCKET.as_ptr(), 0o600, 0) } < 0 {
            return Err(fs::errno());
        }
        run(socket.as_fd())
    })();
    let cleanup = (|| {
        let now = fs::stat_at(status.as_fd(), SOCKET).map_err(|e| e.to_string())?;
        if now.st_dev != original.st_dev
            || now.st_ino != original.st_ino
            || now.st_mode & libc::S_IFMT != libc::S_IFSOCK
            || now.st_uid != owner.0
        {
            return Err("activation socket changed before cleanup".into());
        }
        if unsafe { libc::unlinkat(status.as_raw_fd(), SOCKET.as_ptr(), 0) } < 0 {
            return Err(fs::errno());
        }
        status.sync_all().map_err(|e| e.to_string())
    })();
    match (result, cleanup) {
        (Err(run), Err(cleanup)) => Err(format!("{run}; socket cleanup: {cleanup}")),
        (value, Ok(())) => value,
        (_, Err(err)) => Err(err),
    }
}

fn serve(
    root: &Path,
    record: &Record,
    owner: Owner,
    cancel: BorrowedFd<'_>,
    deadline: Option<Instant>,
    namespace: impl FnOnce() -> Result<(File, Namespace), String>,
) -> Result<Proof, String> {
    let status = selected_status(root, record, owner)?;
    let generation = root.join("generations").join(&record.generation);
    let bytes = read_selected(&generation, "activation.key", owner, 32)?;
    if record.files.get("status/activation.key") != Some(&sha256(&bytes)) {
        return Err("wrong generation authenticator".into());
    }
    let key = Key::from_bytes(
        bytes
            .try_into()
            .map_err(|_| "invalid activation key length")?,
    );
    listener(&status, owner, |socket| {
        let peer = accept(&Exchange {
            socket,
            cancel,
            deadline: phase_deadline(deadline),
        })?;
        let server = Server {
            key: &key,
            connection: Exchange {
                socket: peer.as_fd(),
                cancel,
                deadline: phase_deadline(deadline),
            },
        };
        verify_peer(peer.as_fd(), owner)?;
        let hello = server.hello(|nonce| record.hello(nonce))?;
        let (file, identity) = namespace()?;
        let offer = server.offer(
            hello,
            identity,
            file.as_fd(),
            random_hex::<32>().map_err(|e| e.to_string())?,
        )?;
        server.authorize(offer, |ns| read_proof(&generation, record, ns, owner))
    })
}

pub fn await_activation(
    record: &Record,
    cancel: BorrowedFd<'_>,
    deadline: Option<Instant>,
) -> Result<Proof, String> {
    if std::process::id() != 1 || unsafe { libc::geteuid() } != 0 {
        return Err("activation requires root PID 1".into());
    }
    let root = Path::new(std::ffi::OsStr::from_bytes(mounts::NATIVE));
    serve(root, record, (0, 0), cancel, deadline, || {
        network_namespace("/proc/self/ns/net")
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::fd::FromRawFd;

    #[test]
    #[ignore = "the controller's TestRustGenerationActivation supplies a private generation and descriptors"]
    fn controller_generation() {
        let root = std::env::var_os("YOLOCTL_TEST_NATIVE").unwrap();
        let root = Path::new(&root);
        let record: Record =
            json::decode(&std::fs::read(root.join("current.json")).unwrap()).unwrap();
        // Both ExtraFiles belong to this isolated test. The offered descriptor is a regular fixture.
        let cancel = unsafe { File::from_raw_fd(3) };
        let fixture = unsafe { File::from_raw_fd(4) };
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        let result = serve(root, &record, owner, cancel.as_fd(), None, || {
            let st = fixture.metadata().map_err(|e| e.to_string())?;
            Ok((
                fixture,
                Namespace {
                    device: st.dev(),
                    inode: st.ino(),
                },
            ))
        });
        let outcome = result
            .map(|proof| proof.mode)
            .unwrap_or_else(|_| "refused".into());
        std::fs::write("rust-result", outcome).unwrap();
    }

    #[test]
    fn caller_deadline_and_peer_credentials() {
        let early = Instant::now();
        assert_eq!(phase_deadline(Some(early)), early);
        let (peer, _other) = std::os::unix::net::UnixStream::pair().unwrap();
        let ids = unsafe { (libc::geteuid(), libc::getegid()) };
        assert!(verify_peer(peer.as_fd(), ids).is_ok());
        assert!(verify_peer(peer.as_fd(), (ids.0, ids.1 ^ 1)).is_err());
    }
}
