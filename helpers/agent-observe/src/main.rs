//! The box agent reporter. C `main` instead of Rust's: the runtime's start
//! would ignore SIGPIPE and open /dev/null on closed standard descriptors,
//! and the person's status line command must get both as the agent gave them.
#![no_main]

#[no_mangle]
extern "C" fn main(argc: libc::c_int, argv: *const *const libc::c_char) -> libc::c_int {
    // SAFETY: the kernel's argument vector, argc entries.
    let args = unsafe { yoloctl_agent_observe::args(argc, argv) };
    yoloctl_agent_observe::run(&yoloctl_agent_observe::Paths::default(), &args)
}
