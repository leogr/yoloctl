//! Buffered nonblocking copies for the two halves of one SSH connection.
use std::io::{self, Read, Write};
use std::net::Shutdown;
use std::os::fd::AsRawFd;
use std::os::unix::net::UnixStream;

const CLOSED: i16 = libc::POLLHUP | libc::POLLERR | libc::POLLNVAL;

pub(super) fn poll_fd(socket: &impl AsRawFd, events: i16) -> libc::pollfd {
    libc::pollfd {
        // Linux reports HUP even for zero interest. Omit an idle half.
        fd: if events == 0 { -1 } else { socket.as_raw_fd() },
        events,
        revents: 0,
    }
}

#[derive(Default)]
struct Direction {
    bytes: Vec<u8>,
    start: usize,
    end: usize,
    eof: bool,
}

impl Direction {
    fn read_interest(&self) -> i16 {
        if !self.eof && self.start == self.end {
            libc::POLLIN
        } else {
            0
        }
    }

    fn write_interest(&self) -> i16 {
        if self.start < self.end {
            libc::POLLOUT
        } else {
            0
        }
    }

    fn advance(
        &mut self,
        mut src: &UnixStream,
        mut dst: &UnixStream,
        from: i16,
        to: i16,
    ) -> io::Result<()> {
        if self.read_interest() != 0 && from & (libc::POLLIN | CLOSED) != 0 {
            self.bytes.resize(8192, 0);
            match src.read(&mut self.bytes) {
                Ok(0) => {
                    self.eof = true;
                    dst.shutdown(Shutdown::Write)?;
                }
                Ok(n) => {
                    self.start = 0;
                    self.end = n;
                }
                Err(e) if retry(&e) => (),
                Err(e) => return Err(e),
            }
        }
        if self.start < self.end && to & (libc::POLLOUT | CLOSED) != 0 {
            match dst.write(&self.bytes[self.start..self.end]) {
                Ok(0) => return Err(io::ErrorKind::WriteZero.into()),
                Ok(n) => self.start += n,
                Err(e) if retry(&e) => (),
                Err(e) => return Err(e),
            }
        }
        Ok(())
    }
}

fn retry(e: &io::Error) -> bool {
    matches!(
        e.kind(),
        io::ErrorKind::WouldBlock | io::ErrorKind::Interrupted
    )
}

pub(super) struct Connection {
    public: UnixStream,
    private: UnixStream,
    request: Direction,
    response: Direction,
}

impl Connection {
    pub(super) fn new(public: UnixStream, private: UnixStream) -> Self {
        Self {
            public,
            private,
            request: Direction::default(),
            response: Direction::default(),
        }
    }

    pub(super) fn interests(&self) -> [libc::pollfd; 2] {
        [
            poll_fd(
                &self.public,
                self.request.read_interest() | self.response.write_interest(),
            ),
            poll_fd(
                &self.private,
                self.response.read_interest() | self.request.write_interest(),
            ),
        ]
    }

    pub(super) fn active(&mut self, public: i16, private: i16) -> bool {
        self.request
            .advance(&self.public, &self.private, public, private)
            .is_ok()
            && self
                .response
                .advance(&self.private, &self.public, private, public)
                .is_ok()
            && !(self.request.eof && self.response.eof)
    }
}
