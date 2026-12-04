//! Atomic Unix seqpacket transfer for the activation exchange.
use rustix::net::{SendAncillaryBuffer, SendAncillaryMessage, SendFlags, sendmsg};
use std::io;
use std::io::IoSlice;
use std::mem::{self, MaybeUninit};
use std::os::fd::{AsRawFd, BorrowedFd, FromRawFd, OwnedFd};
use std::time::Instant;

pub const LIMIT: usize = 16 << 10;
const INVALID: &str = "invalid, truncated or unexpected activation packet/descriptor count";

enum AttemptError {
    Kernel(io::Error),
    Protocol(&'static str),
}

impl From<&'static str> for AttemptError {
    fn from(message: &'static str) -> Self {
        Self::Protocol(message)
    }
}

/// The connection setup and the exchange each receive one absolute deadline.
/// After either an accepted request or a successful write no request is replayed.
pub struct Exchange<'a> {
    pub socket: BorrowedFd<'a>,
    pub cancel: BorrowedFd<'a>,
    pub deadline: Instant,
}

impl Exchange<'_> {
    pub(crate) fn wait(&self, write: bool) -> Result<(), String> {
        let interest = if write { libc::POLLOUT } else { libc::POLLIN };
        let mut fds = [
            libc::pollfd {
                fd: self.socket.as_raw_fd(),
                events: interest,
                revents: 0,
            },
            libc::pollfd {
                fd: self.cancel.as_raw_fd(),
                events: libc::POLLIN,
                revents: 0,
            },
        ];
        loop {
            let time = self.deadline.saturating_duration_since(Instant::now());
            if time.is_zero() {
                return Err("activation exchange timed out".into());
            }
            let timeout = libc::timespec {
                tv_sec: time.as_secs() as _,
                tv_nsec: time.subsec_nanos() as _,
            };
            let result = unsafe {
                libc::ppoll(fds.as_mut_ptr(), fds.len() as _, &timeout, std::ptr::null())
            };
            if result == 0 {
                return Err("activation exchange timed out".into());
            }
            if result < 0 {
                let err = io::Error::last_os_error();
                if err.kind() == io::ErrorKind::Interrupted {
                    continue;
                }
                return Err(err.to_string());
            }
            if fds[1].revents != 0 {
                return Err("activation exchange cancelled".into());
            }
            if fds[0].revents != 0 {
                return Ok(());
            }
        }
    }

    fn transfer<T>(
        &self,
        write: bool,
        mut try_once: impl FnMut() -> Result<T, AttemptError>,
    ) -> Result<T, String> {
        loop {
            self.wait(write)?;
            match try_once() {
                Ok(value) => return Ok(value),
                Err(AttemptError::Protocol(message)) => return Err(message.into()),
                Err(AttemptError::Kernel(e)) if e.kind() == io::ErrorKind::WouldBlock => continue,
                Err(AttemptError::Kernel(e)) if write && e.kind() == io::ErrorKind::Interrupted => {
                    continue;
                }
                Err(AttemptError::Kernel(e)) => {
                    return Err(e.to_string());
                }
            }
        }
    }

    pub fn send(&self, body: &[u8], descriptor: Option<BorrowedFd<'_>>) -> Result<(), String> {
        if body.is_empty() || body.len() >= LIMIT {
            return Err("activation message exceeds its bound".into());
        }
        self.transfer(true, || try_send(self.socket, body, descriptor))
    }
    pub fn receive(&self, expected: usize) -> Result<(Vec<u8>, Vec<OwnedFd>), String> {
        self.transfer(false, || try_receive(self.socket, expected))
    }
}

fn try_send(
    socket: BorrowedFd<'_>,
    body: &[u8],
    descriptor: Option<BorrowedFd<'_>>,
) -> Result<(), AttemptError> {
    let mut storage = [MaybeUninit::uninit(); rustix::cmsg_space!(ScmRights(1))];
    let mut control = SendAncillaryBuffer::new(&mut storage);
    let rights;
    if let Some(fd) = descriptor {
        rights = [fd];
        assert!(control.push(SendAncillaryMessage::ScmRights(&rights)));
    }
    let n = sendmsg(
        socket,
        &[IoSlice::new(body)],
        &mut control,
        SendFlags::NOSIGNAL | SendFlags::DONTWAIT,
    )
    .map_err(|e| AttemptError::Kernel(e.into()))?;
    if n != body.len() {
        return Err("incomplete activation packet send".into());
    }
    Ok(())
}

fn try_receive(
    socket: BorrowedFd<'_>,
    expected_fds: usize,
) -> Result<(Vec<u8>, Vec<OwnedFd>), AttemptError> {
    let mut body = vec![0; LIMIT];
    let mut iov = libc::iovec {
        iov_base: body.as_mut_ptr().cast(),
        iov_len: body.len(),
    };
    // cmsg iterators which skip unrecognized ancillary types would accept
    // packets rejected by the controller. Inspect every delivered header.
    const SPACE: usize = unsafe { libc::CMSG_SPACE(8 * size_of::<i32>() as u32) } as usize;
    let mut control = [0usize; SPACE.div_ceil(size_of::<usize>())];
    let mut hdr: libc::msghdr = unsafe { mem::zeroed() };
    hdr.msg_iov = &mut iov;
    hdr.msg_iovlen = 1;
    hdr.msg_control = control.as_mut_ptr().cast();
    hdr.msg_controllen = SPACE as _;
    let n = unsafe {
        libc::recvmsg(
            socket.as_raw_fd(),
            &mut hdr,
            libc::MSG_CMSG_CLOEXEC | libc::MSG_DONTWAIT,
        )
    };
    if n < 0 {
        return Err(AttemptError::Kernel(io::Error::last_os_error()));
    }

    let mut descriptors = Vec::new();
    let mut valid = true;
    // recvmsg populated this aligned control area; all file descriptors it
    // installed are owned here, including when a later validation fails.
    let mut item = unsafe { libc::CMSG_FIRSTHDR(&hdr) };
    while !item.is_null() {
        let c = unsafe { &*item };
        let length = c.cmsg_len as usize;
        let head = unsafe { libc::CMSG_LEN(0) } as usize;
        let used = item as usize - control.as_ptr() as usize;
        if length < head || used + length > hdr.msg_controllen as usize {
            valid = false;
            break;
        }
        if c.cmsg_level == libc::SOL_SOCKET && c.cmsg_type == libc::SCM_RIGHTS {
            let payload = unsafe { libc::CMSG_DATA(item).cast::<i32>() };
            for i in 0..(length - head) / size_of::<i32>() {
                descriptors.push(unsafe { OwnedFd::from_raw_fd(payload.add(i).read_unaligned()) });
            }
        } else {
            valid = false;
        }
        item = unsafe { libc::CMSG_NXTHDR(&hdr, item) };
    }
    if !valid
        || hdr.msg_flags & (libc::MSG_TRUNC | libc::MSG_CTRUNC) != 0
        || descriptors.len() != expected_fds
        || n == 0
        || n as usize >= LIMIT
    {
        return Err(INVALID.into());
    }
    body.truncate(n as usize);
    Ok((body, descriptors))
}

#[cfg(test)]
mod tests {
    use super::*;
    use rustix::net::{AddressFamily, SocketFlags, SocketType, socketpair};
    use std::os::unix::fs::MetadataExt;
    use std::{fs::File, os::fd::AsFd};
    #[test]
    fn exact_count_identity_cloexec_and_truncation() {
        let (a, b) = socketpair(
            AddressFamily::UNIX,
            SocketType::SEQPACKET,
            SocketFlags::CLOEXEC,
            None,
        )
        .unwrap();
        let (_signal, cancel) = std::os::unix::net::UnixStream::pair().unwrap();
        let connection = |socket| Exchange {
            socket,
            cancel: cancel.as_fd(),
            deadline: Instant::now() + std::time::Duration::from_secs(120),
        };
        let sender = connection(a.as_fd());
        let receiver = connection(b.as_fd());
        let file = File::open("/dev/null").unwrap();
        sender.send(b"one", Some(file.as_fd())).unwrap();
        let (body, mut fds) = receiver.receive(1).unwrap();
        assert_eq!(body, b"one");
        let received = File::from(fds.pop().unwrap());
        assert_eq!(
            file.metadata().unwrap().ino(),
            received.metadata().unwrap().ino()
        );
        assert_ne!(
            unsafe { libc::fcntl(received.as_raw_fd(), libc::F_GETFD) } & libc::FD_CLOEXEC,
            0
        );
        for count in [0, 2, 12] {
            let rights = vec![file.as_fd(); count];
            let mut storage = [MaybeUninit::uninit(); rustix::cmsg_space!(ScmRights(12))];
            let mut control = SendAncillaryBuffer::new(&mut storage);
            if count != 0 {
                assert!(control.push(SendAncillaryMessage::ScmRights(&rights)));
            }
            sendmsg(
                &a,
                &[IoSlice::new(b"packet")],
                &mut control,
                SendFlags::empty(),
            )
            .unwrap();
            assert!(receiver.receive(1).is_err());
        }
        let huge = vec![b'x'; LIMIT + 1];
        sendmsg(
            &a,
            &[IoSlice::new(&huge)],
            &mut SendAncillaryBuffer::default(),
            SendFlags::empty(),
        )
        .unwrap();
        assert!(receiver.receive(0).is_err());
    }
}

#[cfg(test)]
mod waits {
    use super::*;
    use rustix::net::{AddressFamily, SocketFlags, SocketType, socketpair};
    use std::{
        io::Write,
        os::{fd::AsFd, unix::net::UnixStream},
        thread,
        time::Duration,
    };
    #[test]
    fn delayed_packet_and_cancellation_share_the_exchange_deadline() {
        let (a, b) = socketpair(
            AddressFamily::UNIX,
            SocketType::SEQPACKET,
            SocketFlags::NONBLOCK,
            None,
        )
        .unwrap();
        let (mut stop, cancel) = UnixStream::pair().unwrap();
        let deadline = Instant::now() + Duration::from_secs(120);
        let receiver = Exchange {
            socket: b.as_fd(),
            cancel: cancel.as_fd(),
            deadline,
        };
        thread::scope(|scope| {
            scope.spawn(|| {
                thread::sleep(Duration::from_millis(20));
                let sender = Exchange {
                    socket: a.as_fd(),
                    cancel: cancel.as_fd(),
                    deadline,
                };
                sender.send(b"delayed", None).unwrap();
            });
            assert_eq!(receiver.receive(0).unwrap().0, b"delayed");
        });
        thread::scope(|scope| {
            scope.spawn(|| {
                thread::sleep(Duration::from_millis(20));
                stop.write_all(&[1]).unwrap();
            });
            assert!(receiver.receive(0).is_err());
        });
        let expired = Exchange {
            deadline: Instant::now(),
            ..receiver
        };
        assert!(expired.receive(0).is_err());
    }
}
