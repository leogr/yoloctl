//! Test build only (feature `harness`): the shipped modes on directories the
//! test names. Never installed.
#![no_main]

#[no_mangle]
extern "C" fn main(argc: libc::c_int, argv: *const *const libc::c_char) -> libc::c_int {
    // SAFETY: the kernel's argument vector, argc entries.
    let args = unsafe { yoloctl_agent_observe::args(argc, argv) };
    let var = |name: &str| std::env::var(name).unwrap_or_else(|_| panic!("{name} is required"));
    let paths = yoloctl_agent_observe::Paths {
        root: var("AGENT_OBSERVE_TEST_ROOT"),
        daemon_dir: var("AGENT_OBSERVE_TEST_DAEMON_DIR"),
        tmp: var("AGENT_OBSERVE_TEST_TMP"),
        prompt: var("AGENT_OBSERVE_TEST_PROMPT"),
    };
    yoloctl_agent_observe::run(&paths, &args)
}
