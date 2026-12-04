//! Poll a local operation and the runtime's cancellation descriptor together.
use rustix::event::{PollFd, PollFlags, Timespec, poll};
use std::io;
use std::os::fd::BorrowedFd;
use std::time::Instant;

pub(crate) enum Wake {
    Timeout,
    Cancelled,
    Ready,
}

pub(crate) fn poll_until(
    cancel: BorrowedFd<'_>,
    interest: Option<(BorrowedFd<'_>, PollFlags)>,
    deadline: Instant,
) -> io::Result<Wake> {
    let count = if interest.is_some() { 2 } else { 1 };
    let (fd, flags) = interest.unwrap_or((cancel, PollFlags::IN));
    let mut fds = [
        PollFd::from_borrowed_fd(cancel, PollFlags::IN),
        PollFd::from_borrowed_fd(fd, flags),
    ];
    loop {
        let timeout = Timespec::try_from(deadline.saturating_duration_since(Instant::now()))
            .map_err(io::Error::other)?;
        match poll(&mut fds[..count], Some(&timeout)) {
            Ok(0) => return Ok(Wake::Timeout),
            Ok(_) if !fds[0].revents().is_empty() => return Ok(Wake::Cancelled),
            Ok(_) => return Ok(Wake::Ready),
            Err(rustix::io::Errno::INTR) => continue,
            Err(e) => return Err(e.into()),
        }
    }
}

pub(crate) fn cancelled(fd: BorrowedFd<'_>) -> io::Result<bool> {
    Ok(matches!(
        poll_until(fd, None, Instant::now())?,
        Wake::Cancelled
    ))
}
