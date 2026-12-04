//! Generation record shared with the native Go controller. Struct declaration
//! order and sorted file keys are part of the authenticated encoding.
use crate::{
    activation::Message,
    entry::Launch,
    fs::clean_absolute,
    wire::{lower_hex, marshal, sha256},
};
use base64::{Engine as _, engine::general_purpose::STANDARD};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

pub const BOUNDARY_FILES: &[&str] = &["bootstrap.json", "server.crt", "server.key"];
pub const SUPERVISOR_FILES: &[&str] = &[
    "runtime-descriptor.json",
    "auth.json",
    "policy.yaml",
    "sandbox-policy.rego",
];

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Artifact {
    pub url: String,
    pub archive_sha256: String,
    pub binary_sha256: String,
    pub member: String,
}
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Platform {
    pub boundary: Artifact,
    pub supervisor: Artifact,
    pub boundary_loader: String,
    pub supervisor_loader: String,
}

#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Binding {
    pub space: String,
    pub disk_id: String,
    pub disk_uuid: String,
    #[serde(rename = "box")]
    pub box_name: String,
    pub incarnation: String,
    pub controller_generation: String,
    pub qualification: String,
    pub policy_sha256: String,
}
pub(crate) fn entity(s: &str, min: usize) -> bool {
    let b = s.as_bytes();
    (min..=63).contains(&b.len())
        && b[0].is_ascii_alphanumeric()
        && b.iter()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'.' | b'_' | b'-'))
}
impl Binding {
    fn validate(&self) -> Result<(), String> {
        if !entity(&self.space, 1) {
            return Err("invalid runtime space name".into());
        }
        if !entity(&self.box_name, 2)
            || matches!(
                self.box_name.as_str(),
                "sessions" | "operators" | "controller" | "operator"
            )
        {
            return Err("invalid runtime box name".into());
        }
        for v in [
            &self.disk_id,
            &self.disk_uuid,
            &self.controller_generation,
            &self.qualification,
        ] {
            if v.is_empty()
                || v.len() > 256
                || v.chars().any(|c| c.is_whitespace() || c.is_control())
            {
                return Err("invalid runtime binding identity".into());
            }
        }
        if !lower_hex(&self.incarnation, 16) || !lower_hex(&self.policy_sha256, 32) {
            return Err("invalid runtime incarnation or policy identity".into());
        }
        Ok(())
    }
    fn digest(&self) -> Result<String, String> {
        self.validate()?;
        let mut bytes = b"yoloctl-openshell-bootstrap-v2\0".to_vec();
        bytes.extend(marshal(self).map_err(|e| e.to_string())?);
        Ok(sha256(&bytes))
    }
}

#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Config {
    pub schema: i64,
    pub binding: Binding,
    pub uid: u32,
    pub gid: u32,
    pub workdir: String,
    pub workspace_read_only: bool,
    pub unconfined_network: bool,
    pub helper_sha256: String,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub main_launcher: bool,
}
impl Config {
    pub fn validate(&self) -> Result<(), String> {
        if self.schema != 2
            || !lower_hex(&self.helper_sha256, 32)
            || !lower_hex(&self.binding.qualification, 32)
        {
            return Err("unsupported runtime bootstrap/helper qualification".into());
        }
        self.binding.validate()?;
        if [self.uid, self.gid]
            .iter()
            .any(|&v| v == 0 || v == u32::MAX || v == 65534)
        {
            return Err("invalid or reserved workload UID/GID".into());
        }
        if self.workdir == "/"
            || !clean_absolute(self.workdir.as_bytes())
            || self.workdir.chars().any(char::is_control)
        {
            return Err("invalid runtime workdir".into());
        }
        Ok(())
    }
    pub fn helper_launch(&self) -> Launch {
        Launch {
            protocol: b"2".to_vec(),
            workdir: self.workdir.as_bytes().to_vec(),
            qualification: self.binding.qualification.clone(),
            helper_sha256: self.helper_sha256.clone(),
            incarnation: self.binding.incarnation.clone(),
        }
    }
}

#[derive(Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Record {
    pub launch: Config,
    pub generation: String,
    pub session_id: String,
    pub artifacts: Platform,
    pub files: BTreeMap<String, String>,
    pub ssh_host_public_key: String,
}

pub fn uuid(s: &str) -> bool {
    s.len() == 36
        && [8, 13, 18, 23].iter().all(|&n| s.as_bytes()[n] == b'-')
        && lower_hex(&s.replace('-', ""), 16)
        && s != "00000000-0000-0000-0000-000000000000"
}

pub fn host_key(line: &str) -> Result<[u8; 32], String> {
    let error = "invalid runtime SSH public identity";
    let encoded = line.strip_prefix("ssh-ed25519 ").ok_or(error)?;
    let blob = STANDARD
        .decode(encoded.strip_suffix('\n').unwrap_or(encoded))
        .map_err(|_| error)?;
    let key = blob
        .strip_prefix(b"\0\0\0\x0bssh-ed25519\0\0\0\x20")
        .ok_or(error)?;
    key.try_into().map_err(|_| error.into())
}

impl Record {
    pub(crate) fn generation_name(&self) -> Result<&str, String> {
        if self
            .generation
            .strip_prefix('g')
            .is_some_and(|id| lower_hex(id, 24))
        {
            Ok(&self.generation)
        } else {
            Err("invalid runtime generation".into())
        }
    }

    pub fn identity(&self) -> String {
        sha256(&marshal(self).expect("record contains only JSON data"))
    }
    pub fn bound_generation(&self) -> Result<String, String> {
        let digest = self.launch.binding.digest()?;
        if !uuid(&self.session_id) {
            return Err("invalid runtime binding/session identity".into());
        }
        let digest = sha256(&[digest.as_bytes(), b"\0", self.session_id.as_bytes()].concat());
        Ok(format!("g{}", &digest[..48]))
    }
    pub fn hello(&self, nonce: &str) -> Result<Message, String> {
        if !lower_hex(nonce, 32) || self.generation.len() != 49 || !uuid(&self.session_id) {
            return Err("invalid native activation identity".into());
        }
        self.launch.validate()?;
        if self.bound_generation()? != self.generation {
            return Err("activation generation does not match native runtime binding".into());
        }
        Ok(Message {
            kind: "hello".into(),
            schema: 2,
            record_sha256: self.identity(),
            client_nonce: nonce.into(),
            ..Message::default()
        })
    }
    pub fn validate(
        &self,
        qualification: &str,
        platform: &Platform,
        rego: &str,
        helper: &str,
    ) -> Result<(), String> {
        self.launch.validate()?;
        if qualification.is_empty()
            || qualification != self.launch.binding.qualification
            || helper != self.launch.helper_sha256
        {
            return Err("runtime record/helper uses a mixed or unqualified release".into());
        }
        if platform != &self.artifacts {
            return Err("runtime record uses a different boundary/supervisor pair".into());
        }
        if self.bound_generation()? != self.generation {
            return Err(
                "runtime generation is not bound to its session and native identity".into(),
            );
        }
        let names = BOUNDARY_FILES
            .iter()
            .map(|n| format!("boundary/{n}"))
            .chain(SUPERVISOR_FILES.iter().map(|n| format!("supervisor/{n}")))
            .chain(std::iter::once("status/activation.key".into()));
        if self.files.len() != 8
            || !names
                .into_iter()
                .all(|n| self.files.get(&n).is_some_and(|s| lower_hex(s, 32)))
        {
            return Err("incomplete runtime file qualification".into());
        }
        if self.files["supervisor/policy.yaml"] != self.launch.binding.policy_sha256
            || self.files["supervisor/sandbox-policy.rego"] != rego
        {
            return Err("runtime policy file identities differ from the selected launch".into());
        }
        host_key(&self.ssh_host_public_key)?;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn record_identity_with_ampersand_in_workdir() {
        let mut record: Record =
            crate::json::decode(include_bytes!("../tests/record.json")).unwrap();
        record.launch.workdir = "/workdir/A&B".into();
        // recordIdentity on this selected record is what the activation peer authenticates.
        assert_eq!(
            record.identity(),
            "f5f0073fff37815a8928bba8c88e7a2dec344e7e40c53a55efc39b046175e7d9"
        );
    }

    #[test]
    fn reference_record_and_authenticated_hello() {
        let raw = include_bytes!("../tests/record.json");
        let record: Record = crate::json::decode(raw).unwrap();
        assert_eq!(marshal(&record).unwrap(), raw.as_slice());
        assert_eq!(
            marshal(&record.hello(&"b".repeat(64)).unwrap()).unwrap(),
            include_bytes!("../tests/record-hello.json").as_slice()
        );
        let valid = |r: &Record| {
            r.validate(
                &record.launch.binding.qualification,
                &record.artifacts,
                &record.files["supervisor/sandbox-policy.rego"],
                &record.launch.helper_sha256,
            )
        };
        assert!(valid(&record).is_ok());
        let mut changed = record.clone();
        changed.files.remove("boundary/server.key");
        assert!(valid(&changed).is_err());
        let mut changed = record.clone();
        changed.session_id = "00000000-0000-4000-8000-000000000002".into();
        assert!(valid(&changed).is_err());
    }
}
