//! Build facts read by the running helper and by the controller's ELF inspector.
use serde::{Deserialize, Serialize};

/// Expand in the command crate so Cargo supplies the executable target name.
/// The section contains the target name, code-generation mode and Cargo build facts.
#[macro_export]
macro_rules! helper_producer {
    () => {{
        #[cfg(all(not(test), not(debug_assertions), panic = "abort"))]
        macro_rules! build_kind {
            () => {
                "release-abort"
            };
        }
        #[cfg(not(all(not(test), not(debug_assertions), panic = "abort")))]
        macro_rules! build_kind {
            () => {
                "development"
            };
        }
        const RAW: &str = concat!(
            env!("CARGO_BIN_NAME"),
            "\n",
            build_kind!(),
            "\n",
            include_str!(concat!(env!("OUT_DIR"), "/producer.json"))
        );
        #[used]
        #[unsafe(link_section = ".yoloctl.producer")]
        static SECTION: [u8; RAW.len()] = *RAW.as_bytes().as_array::<{ RAW.len() }>().unwrap();
        &SECTION
    }};
}

#[derive(Clone, PartialEq, Eq, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Inputs {
    pub schema: u32,
    pub source_sha256: String,
    pub dependencies_sha256: String,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Producer {
    pub inputs: Inputs,
    pub rustc_version: String,
    pub target: String,
    pub profile: String,
    pub opt_level: String,
    pub debug: String,
}

pub fn compiled(section: &[u8]) -> Result<Producer, String> {
    let facts = section
        .strip_prefix(b"yoloctl-openshell-helper\nrelease-abort\n")
        .ok_or("wrong helper command")?;
    crate::json::decode(facts)
}

impl Producer {
    pub fn matches_release(&self, inputs: &Inputs, rustc: &str, arch: &str) -> bool {
        let target = match arch {
            "amd64" => "x86_64-unknown-linux-musl",
            "arm64" => "aarch64-unknown-linux-musl",
            _ => return false,
        };
        self.inputs == *inputs
            && self.rustc_version == rustc
            && self.target == target
            && self.profile == "release"
            && self.opt_level == "3"
            && self.debug == "false"
    }
}
