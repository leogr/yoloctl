use std::path::PathBuf;

// Packaged peers always use the managed paths. Only the test fixture build
// accepts private paths so loopback tests cannot touch a real holder.
#[cfg(not(feature = "fixture"))]
pub fn shim() -> PathBuf {
    "/opt/yoloctl/box-programs/open-url".into()
}

#[cfg(feature = "fixture")]
pub fn shim() -> PathBuf {
    std::env::var_os("YOLOCTL_FIXTURE_SHIM")
        .expect("fixture shim")
        .into()
}

#[cfg(not(feature = "fixture"))]
pub fn socket() -> PathBuf {
    "/tmp/yoloctl-browser/browser.sock".into()
}

#[cfg(feature = "fixture")]
pub fn socket() -> PathBuf {
    std::env::var_os("YOLOCTL_FIXTURE_SOCKET")
        .expect("fixture socket")
        .into()
}
