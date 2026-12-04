//! Read the selected Rust release once for the runtime or either re-exec role.
use crate::{
    elf,
    entry::Launch,
    fs, json,
    material::Selection,
    mounts,
    producer::{self, Inputs, Producer},
    record::{Artifact, Platform},
    wire::{lower_hex, marshal, sha256},
};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

const ARCHES: [&str; 2] = ["amd64", "arm64"];
const PATCHES: [&str; 10] = [
    "unmediated-network.patch",
    "workspace-read-only.patch",
    "v0072-syscall-parity.patch",
    "v0072-process-group-signals.patch",
    "main-raw-input.patch",
    "main-attachments-ended.patch",
    "main-output-backpressure.patch",
    "cargo-ca-bundle.patch",
    "readiness-ssh-logs.patch",
    "missing-signal-target-logs.patch",
];

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Patch {
    name: String,
    sha256: String,
    parent_tree: String,
    tree: String,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Helper {
    protocol: String,
    inputs: Inputs,
    rustc_version: String,
    source_proof_sha256: String,
    build_proof_sha256: BTreeMap<String, String>,
    platforms: BTreeMap<String, Artifact>,
}

// The controller computes the subject digest over this field order.
#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Pins {
    version: String,
    upstream_commit: String,
    upstream_tree: String,
    fork_commit: String,
    fork_tree: String,
    patches: Vec<Patch>,
    platforms: BTreeMap<String, Platform>,
    rego_sha256: String,
    bootstrap_schema: u32,
    protocol_fixture_version: String,
    protocol_fixture_sha256: String,
    helper: Helper,
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Evidence {
    revision: String,
    subject_sha256: String,
    source_proof_sha256: String,
    build_proof_sha256: BTreeMap<String, String>,
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Document {
    pins: Pins,
    qualification: Evidence,
}

fn archive(artifact: &Artifact, member: &str) -> bool {
    let Some(stem) = artifact
        .url
        .strip_prefix("embedded:")
        .and_then(|s| s.strip_suffix(".tar.gz"))
    else {
        return false;
    };
    let allowed = |c: u8| c.is_ascii_lowercase() || c.is_ascii_digit();
    (1..=127).contains(&stem.len())
        && allowed(stem.as_bytes()[0])
        && stem
            .bytes()
            .all(|c| allowed(c) || matches!(c, b'.' | b'_' | b'-'))
        && artifact.member == member
        && lower_hex(&artifact.binary_sha256, 32)
        && lower_hex(&artifact.archive_sha256, 32)
}

fn both<T>(table: &BTreeMap<String, T>) -> bool {
    table.len() == 2 && ARCHES.iter().all(|a| table.contains_key(*a))
}
fn proof_hashes(table: &BTreeMap<String, String>) -> bool {
    both(table) && table.values().all(|v| lower_hex(v, 32))
}
impl Pins {
    fn check(&self, evidence: &Evidence, producer: &Producer, arch: &str) -> Result<(), String> {
        if sha256(&marshal(self).map_err(|e| e.to_string())?) != evidence.subject_sha256
            || !crate::record::entity(&evidence.revision, 1)
            || !lower_hex(&evidence.source_proof_sha256, 32)
            || !proof_hashes(&evidence.build_proof_sha256)
        {
            return Err("unqualified OpenShell release subject".into());
        }
        if self.version != "0.1.10"
            || self.upstream_commit != "152c59d3178039e3fbb4a5595f9fff7216a6be92"
            || self.upstream_tree != "7b67b7ce2816789aff4d334e1c4a9a0d7a7c1c9a"
            || self.bootstrap_schema != 2
            || self.protocol_fixture_version != "workspace-read-only-v2"
            || !lower_hex(&self.protocol_fixture_sha256, 32)
            || !lower_hex(&self.fork_commit, 20)
            || !lower_hex(&self.fork_tree, 20)
            || !lower_hex(&self.rego_sha256, 32)
        {
            return Err("unsupported OpenShell source or bootstrap contract".into());
        }
        if !(2..=PATCHES.len()).contains(&self.patches.len())
            || self.patches[0].sha256
                != "3c5a5700f4ec525b53c7584d5c78d01df3196595707a614609cb3c69f4cee1fa"
            || self.patches[0].tree != "46bcd43d1ee03890d995f6605b5986d07818730c"
        {
            return Err("unsupported OpenShell patch series".into());
        }
        let mut parent = &self.upstream_tree;
        for (patch, name) in self.patches.iter().zip(PATCHES) {
            if patch.name != name
                || &patch.parent_tree != parent
                || !lower_hex(&patch.tree, 20)
                || !lower_hex(&patch.sha256, 32)
            {
                return Err("broken OpenShell source tree chain".into());
            }
            parent = &patch.tree;
        }
        if parent != &self.fork_tree {
            return Err("wrong patched OpenShell tree".into());
        }
        let helper = &self.helper;
        if helper.protocol != "2"
            || helper.inputs.schema != 1
            || !lower_hex(&helper.inputs.source_sha256, 32)
            || !lower_hex(&helper.inputs.dependencies_sha256, 32)
            || !lower_hex(&helper.source_proof_sha256, 32)
            || !proof_hashes(&helper.build_proof_sha256)
            || !producer.matches_release(&helper.inputs, &helper.rustc_version, arch)
        {
            return Err("helper build differs from the selected producer".into());
        }
        if !both(&self.platforms) || !both(&helper.platforms) {
            return Err("incomplete platform qualification".into());
        }
        for a in ARCHES {
            let pair = &self.platforms[a];
            if pair.boundary_loader.is_empty()
                || pair.supervisor_loader.is_empty()
                || pair.boundary.url == pair.supervisor.url
                || !archive(&pair.boundary, "openshell-sandbox")
                || !archive(&pair.supervisor, "openshell-supervisor")
                || !archive(&helper.platforms[a], "yoloctl-openshell-helper")
            {
                return Err("incomplete OpenShell artifacts".into());
            }
        }
        if helper.platforms["amd64"].url == helper.platforms["arm64"].url {
            return Err("helper archives must identify one architecture each".into());
        }
        Ok(())
    }
}

pub struct Qualified {
    digest: String,
    pub(crate) manifest: Vec<u8>,
    platform: Platform,
    rego: String,
    helper: String,
}

impl Qualified {
    pub fn projected(launch: &Launch, compiled_section: &[u8]) -> Result<Self, String> {
        let dir = fs::directory(mounts::ARTIFACTS, false)?;
        let file = fs::regular(&dir, b"qualification.json", 0o444, 0, 0, 1 << 20)?;
        let raw = fs::read_bounded(file, 1 << 20)?;
        Self::decode(
            raw,
            launch,
            &producer::compiled(compiled_section)?,
            elf::ARCH,
        )
    }

    fn decode(
        raw: Vec<u8>,
        launch: &Launch,
        producer: &Producer,
        arch: &str,
    ) -> Result<Self, String> {
        let digest = sha256(&raw);
        if raw.len() > 1 << 20 || digest != launch.qualification {
            return Err("manifest differs from selected qualification".into());
        }
        let Document {
            mut pins,
            qualification,
        } = json::decode(&raw)?;
        pins.check(&qualification, producer, arch)?;
        let helper = pins
            .helper
            .platforms
            .remove(arch)
            .ok_or("missing selected helper")?
            .binary_sha256;
        if helper != launch.helper_sha256 {
            return Err("manifest names a different helper".into());
        }
        Ok(Self {
            digest,
            manifest: raw,
            platform: pins
                .platforms
                .remove(arch)
                .ok_or("missing selected platform")?,
            rego: pins.rego_sha256,
            helper,
        })
    }

    pub fn selection(&self) -> Selection<'_> {
        Selection {
            qualification: &self.digest,
            platform: &self.platform,
            rego_sha256: &self.rego,
            helper_sha256: &self.helper,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    #[ignore = "the controller's TestRustQualification supplies the selected manifest and launch"]
    fn controller_qualification() {
        let read = |file| std::fs::read(file).unwrap();
        let launch = Launch {
            qualification: std::fs::read_to_string("selected-manifest").unwrap(),
            helper_sha256: std::fs::read_to_string("selected-helper").unwrap(),
            ..Launch::default()
        };
        let facts = producer::compiled(&read("producer")).unwrap();
        let result = Qualified::decode(read("manifest.json"), &launch, &facts, elf::ARCH);
        let selected=result.map(|release| {
            let selection=release.selection();
            serde_json::json!({"qualification":selection.qualification,"helper":selection.helper_sha256,
                               "platform":selection.platform,"rego":selection.rego_sha256})
        }).ok();
        std::fs::write("rust-result", serde_json::to_vec(&selected).unwrap()).unwrap();
    }
}
