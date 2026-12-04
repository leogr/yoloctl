//! Boundary network setup after activation, in the private child mount view.
use crate::{
    activation::Namespace, activation_server::network_namespace, entry::Role, fs, handoff::Handoff,
    resolver, views,
};
use rustix::{
    fs::{self as rfs, Mode, OFlags},
    mount::{self, MountFlags},
    net::{
        self, AddressFamily, RecvFlags, SendFlags, SocketFlags, SocketType,
        netlink::SocketAddrNetlink,
    },
};
use std::fs::File;
use std::io::{self, Read, Write};
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::fs::MetadataExt;
use std::path::Path;

const FLOOR: &str = "/proc/sys/net/ipv4/ip_unprivileged_port_start";

impl Handoff {
    /// Called by the private entry on the thread that will exec. An error is terminal.
    pub(super) fn prepare_child(&self) -> Result<(), String> {
        self.prepare_view()?;
        if self.role == Role::Boundary {
            let config = &self.payload.record.launch;
            prepare_network(config.unconfined_network, self.proof.namespace)
                .map_err(|e| e.to_string())?;
            if !config.unconfined_network {
                resolver::prepare(&config.workdir).map_err(|e| e.to_string())?;
            }
        }
        Ok(())
    }
}

fn current_network() -> io::Result<Namespace> {
    Ok(network_namespace("/proc/thread-self/ns/net")
        .map_err(io::Error::other)?
        .1)
}

fn prepare_network(unconfined: bool, selected: Namespace) -> io::Result<()> {
    views::require_private_child()?;
    select_network(
        unconfined,
        selected,
        current_network,
        || {
            if unsafe { libc::unshare(libc::CLONE_NEWNET) } < 0 {
                Err(io::Error::last_os_error())
            } else {
                Ok(())
            }
        },
        bring_up_loopback,
    )?;
    prepare_port_floor()
}

fn select_network(
    unconfined: bool,
    selected: Namespace,
    mut current: impl FnMut() -> io::Result<Namespace>,
    isolate: impl FnOnce() -> io::Result<()>,
    enable_loopback: impl FnOnce() -> io::Result<()>,
) -> io::Result<()> {
    if current()? != selected {
        return Err(io::Error::other(
            "boundary network differs from its activation proof",
        ));
    }
    if !unconfined {
        isolate()?;
        if current()? == selected {
            return Err(io::Error::other(
                "boundary still has the inherited network namespace",
            ));
        }
        enable_loopback()?;
    }
    Ok(())
}

fn bring_up_loopback() -> io::Result<()> {
    let socket = net::socket_with(
        AddressFamily::INET,
        SocketType::DGRAM,
        SocketFlags::CLOEXEC,
        None,
    )?;
    let mut request: libc::ifreq = unsafe { std::mem::zeroed() };
    request.ifr_name[0] = b'l' as libc::c_char;
    request.ifr_name[1] = b'o' as libc::c_char;
    if unsafe { libc::ioctl(socket.as_raw_fd(), libc::SIOCGIFFLAGS as _, &mut request) } < 0 {
        return Err(io::Error::last_os_error());
    }
    let flags = unsafe { request.ifr_ifru.ifru_flags };
    if flags & libc::IFF_LOOPBACK as i16 == 0 {
        return Err(io::Error::other("lo is not a loopback interface"));
    }
    request.ifr_ifru.ifru_flags = flags | libc::IFF_UP as i16;
    if unsafe { libc::ioctl(socket.as_raw_fd(), libc::SIOCSIFFLAGS as _, &request) } < 0 {
        return Err(io::Error::last_os_error());
    }
    verify_interfaces()
}

fn verify_interfaces() -> io::Result<()> {
    // Protocol zero on AF_NETLINK selects NETLINK_ROUTE.
    let socket = net::socket_with(
        AddressFamily::NETLINK,
        SocketType::RAW,
        SocketFlags::CLOEXEC,
        None,
    )?;
    let kernel = SocketAddrNetlink::new(0, 0);
    net::bind(&socket, &kernel)?;
    let port = SocketAddrNetlink::try_from(net::getsockname(&socket)?)?.pid();
    // nlmsghdr followed by rtgenmsg with AF_UNSPEC.
    let mut request = [0u8; 17];
    request[..4].copy_from_slice(&17u32.to_ne_bytes());
    request[4..6].copy_from_slice(&libc::RTM_GETLINK.to_ne_bytes());
    request[6..8].copy_from_slice(&((libc::NLM_F_DUMP | libc::NLM_F_REQUEST) as u16).to_ne_bytes());
    request[8..12].copy_from_slice(&1u32.to_ne_bytes());
    net::sendto(&socket, &request, SendFlags::empty(), &kernel)?;
    let page = unsafe { libc::sysconf(libc::_SC_PAGESIZE) };
    if page <= 0 {
        return Err(io::Error::other("invalid system page size"));
    }
    let mut buffer = vec![0; page as usize];
    let mut total = 0;
    let mut seen = false;
    loop {
        let (_, size) = net::recv(&socket, buffer.as_mut_slice(), RecvFlags::TRUNC)?;
        total += size;
        if size > buffer.len() || total > 1 << 20 {
            return Err(io::Error::other("incomplete or oversized link dump"));
        }
        if link_datagram(&buffer[..size], port, &mut seen)? {
            return Ok(());
        }
    }
}

fn link_datagram(mut data: &[u8], port: u32, seen: &mut bool) -> io::Result<bool> {
    let invalid = || io::Error::other("invalid link dump");
    let mut done = false;
    if data.is_empty() {
        return Err(invalid());
    }
    while !data.is_empty() {
        let header = data.get(..16).ok_or_else(invalid)?;
        let len = u32::from_ne_bytes(header[..4].try_into().unwrap()) as usize;
        let kind = u16::from_ne_bytes(header[4..6].try_into().unwrap());
        if header[8..12] != 1u32.to_ne_bytes() || header[12..16] != port.to_ne_bytes() {
            return Err(invalid());
        }
        let body = data.get(16..len).ok_or_else(invalid)?;
        match kind {
            libc::RTM_NEWLINK if !*seen => {
                verify_link(body)?;
                *seen = true;
            }
            n if i32::from(n) == libc::NLMSG_DONE => done = true,
            _ => return Err(invalid()),
        }
        data = data.get(len.next_multiple_of(4)..).ok_or_else(invalid)?;
    }
    if done && !*seen {
        return Err(invalid());
    }
    Ok(done)
}

fn verify_link(body: &[u8]) -> io::Result<()> {
    let invalid = || io::Error::other("namespace must contain only an active lo");
    // struct ifinfomsg, then aligned struct rtattr records.
    let header = body.get(..16).ok_or_else(invalid)?;
    let index = i32::from_ne_bytes(header[4..8].try_into().unwrap());
    let flags = u32::from_ne_bytes(header[8..12].try_into().unwrap());
    let required = (libc::IFF_LOOPBACK | libc::IFF_UP) as u32;
    if index <= 0 || flags & required != required {
        return Err(invalid());
    }
    let mut attrs = &body[16..];
    let mut named = false;
    while !attrs.is_empty() {
        let header = attrs.get(..4).ok_or_else(invalid)?;
        let len = u16::from_ne_bytes(header[..2].try_into().unwrap()) as usize;
        let kind = u16::from_ne_bytes(header[2..].try_into().unwrap());
        let value = attrs.get(4..len).ok_or_else(invalid)?;
        if kind == libc::IFLA_IFNAME {
            if named || value != b"lo\0" {
                return Err(invalid());
            }
            named = true;
        }
        attrs = attrs.get(len.next_multiple_of(4)..).ok_or_else(invalid)?;
    }
    if !named {
        return Err(invalid());
    }
    Ok(())
}

fn prepare_port_floor() -> io::Result<()> {
    let target = Path::new(FLOOR);
    let parent = fs::directory(b"/proc/sys/net/ipv4", false).map_err(io::Error::other)?;
    let flags = OFlags::NOFOLLOW | OFlags::CLOEXEC | OFlags::NONBLOCK;
    let source = File::from(rfs::openat(
        &parent,
        c"ip_unprivileged_port_start",
        flags | OFlags::RDONLY,
        Mode::empty(),
    )?);
    let st = source.metadata()?;
    if !st.is_file()
        || (st.uid(), st.gid()) != (0, 0)
        || fs::filesystem(source.as_fd())?.f_type as u64 != libc::PROC_SUPER_MAGIC as u64
    {
        return Err(io::Error::other("unexpected port-floor source"));
    }
    let protection = MountFlags::NOSUID | MountFlags::NODEV | MountFlags::NOEXEC;
    views::bind_file(&source, target, protection)?;
    write_floor(target)?;
    mount::mount_remount(
        target,
        MountFlags::BIND | protection | MountFlags::RDONLY,
        c"",
    )?;
    let st = rfs::statfs(target)?;
    if st.f_type as u64 != libc::PROC_SUPER_MAGIC as u64
        || st.f_flags as libc::c_ulong & libc::ST_RDONLY == 0
    {
        return Err(io::Error::other("port floor is not on read-only procfs"));
    }
    check_floor_value(target)
}

fn write_floor(target: &Path) -> io::Result<()> {
    let flags = OFlags::NOFOLLOW | OFlags::CLOEXEC | OFlags::NONBLOCK;
    let mut writer = File::from(rfs::open(target, flags | OFlags::WRONLY, Mode::empty())?);
    writer.write_all(b"0\n")?;
    fs::close(writer).map_err(io::Error::other)?;
    Ok(())
}

fn check_floor_value(target: &Path) -> io::Result<()> {
    let flags = OFlags::NOFOLLOW | OFlags::CLOEXEC | OFlags::NONBLOCK;
    let file = File::from(rfs::open(target, flags | OFlags::RDONLY, Mode::empty())?);
    let mut raw = Vec::new();
    (&file).take(32).read_to_end(&mut raw)?;
    fs::close(file).map_err(io::Error::other)?;
    if raw.trim_ascii() != b"0" {
        return Err(io::Error::other("port-floor write did not take effect"));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::Cell;

    #[test]
    fn only_a_fresh_confined_namespace_enables_loopback() {
        let original = Namespace {
            device: 1,
            inode: 2,
        };
        let other = Namespace {
            device: 1,
            inode: 3,
        };
        for (unconfined, first, after, accepted, expected_isolate, expected_loopback) in [
            (true, original, original, true, false, false),
            (false, original, other, true, true, true),
            (false, original, original, false, true, false),
            (false, other, other, false, false, false),
            (true, other, original, false, false, false),
        ] {
            let isolated = Cell::new(false);
            let mut loopback = false;
            let result = select_network(
                unconfined,
                original,
                || Ok(if isolated.get() { after } else { first }),
                || {
                    isolated.set(true);
                    Ok(())
                },
                || {
                    loopback = true;
                    Ok(())
                },
            );
            assert_eq!(
                (result.is_ok(), isolated.get(), loopback),
                (accepted, expected_isolate, expected_loopback)
            );
        }
    }

    #[test]
    #[ignore = "the controller's TestRustLoopbackInventory supplies route netlink frames"]
    fn controller_links() {
        let raw = std::fs::read("links.bin").unwrap();
        let mut seen = false;
        let ok = link_datagram(&raw, 428, &mut seen).unwrap_or(false);
        // Linux can deliver NLMSG_DONE in a separate datagram.
        let (links, done) = raw.split_at(raw.len() - 16);
        let mut seen = false;
        let split = (links.is_empty() || matches!(link_datagram(links, 428, &mut seen), Ok(false)))
            && link_datagram(done, 428, &mut seen).unwrap_or(false);
        assert_eq!(split, ok);
        std::fs::write("rust-result", ok.to_string()).unwrap();
    }

    #[test]
    #[ignore = "the controller's TestRustPortFloorValue supplies a regular fixture file"]
    fn scalar_value() {
        let path = Path::new("floor");
        let before = check_floor_value(Path::new("floor-input")).is_ok();
        write_floor(path).unwrap();
        let after = check_floor_value(path).is_ok();
        std::fs::write("rust-result", format!("{before} {after}")).unwrap();
    }
}
