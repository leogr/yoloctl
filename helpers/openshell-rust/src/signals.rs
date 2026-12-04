//! PID 1 latches termination requests on the descriptor consumed by activation and monitoring.
use std::io;
use std::os::fd::{AsFd, AsRawFd, BorrowedFd, OwnedFd};
use std::sync::OnceLock;

// A handler can run on the relay thread as well as the main thread. The
// descriptor belongs to the process for its entire life and is close-on-exec.
static WAKE: OnceLock<OwnedFd> = OnceLock::new();

extern "C" fn request_stop(_: libc::c_int) {
    if let Some(fd) = WAKE.get() {
        let one = 1u64;
        unsafe {
            let errno = libc::__errno_location();
            let saved = *errno;
            libc::write(fd.as_raw_fd(), (&raw const one).cast(), size_of_val(&one));
            *errno = saved;
        }
    }
}

pub(crate) fn install() -> io::Result<BorrowedFd<'static>> {
    use rustix::event::{EventfdFlags, eventfd};
    let fd = eventfd(0, EventfdFlags::CLOEXEC | EventfdFlags::NONBLOCK)?;
    WAKE.set(fd)
        .map_err(|_| io::Error::other("stop signals already installed"))?;
    unsafe {
        // Linux namespace init needs caught dispositions for these signals.
        let mut action: libc::sigaction = std::mem::zeroed();
        libc::sigemptyset(&mut action.sa_mask);
        action.sa_flags = libc::SA_RESTART;
        action.sa_sigaction = request_stop as *const () as usize;
        let mut mask: libc::sigset_t = std::mem::zeroed();
        libc::sigemptyset(&mut mask);
        for signal in [libc::SIGTERM, libc::SIGINT, libc::SIGQUIT] {
            if libc::sigaction(signal, &action, std::ptr::null_mut()) < 0 {
                return Err(io::Error::last_os_error());
            }
            libc::sigaddset(&mut mask, signal);
        }
        let err = libc::pthread_sigmask(libc::SIG_UNBLOCK, &mask, std::ptr::null_mut());
        if err != 0 {
            return Err(io::Error::from_raw_os_error(err));
        }
        // Keep children waitable even if a launcher inherited SIGCHLD ignored.
        action.sa_sigaction = libc::SIG_DFL;
        if libc::sigaction(libc::SIGCHLD, &action, std::ptr::null_mut()) < 0 {
            return Err(io::Error::last_os_error());
        }
    }
    Ok(WAKE.get().unwrap().as_fd())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::wait::{Wake, cancelled, poll_until};
    use std::time::{Duration, Instant};

    #[test]
    #[ignore = "the controller's TestRustStopSignal runs each signal in a separate process"]
    fn controller_signal() {
        let signal = std::env::var("YOLOCTL_TEST_SIGNAL")
            .unwrap()
            .parse::<i32>()
            .unwrap();
        let wake = install().unwrap();
        assert!(!cancelled(wake).unwrap());
        // The relay can receive a process signal while the main thread polls.
        let sender = std::thread::spawn(move || {
            assert_eq!(unsafe { libc::raise(signal) }, 0);
        });
        let result = poll_until(wake, None, Instant::now() + Duration::from_secs(5)).unwrap();
        sender.join().unwrap();
        assert!(matches!(result, Wake::Cancelled));
        assert!(cancelled(wake).unwrap());
        std::fs::write("rust-result", "cancelled").unwrap();
    }
}
