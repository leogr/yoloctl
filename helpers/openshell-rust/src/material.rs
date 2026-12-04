//! Verify the selected and immutable generation bytes before constructing either
//! child's private file set. Material is never a CLI argument or diagnostic.
use crate::{
    entry::{Launch, Role},
    environment, fs, installed, json, mounts,
    record::{BOUNDARY_FILES, Platform, Record, SUPERVISOR_FILES},
    wire::sha256,
    workspace,
};
use base64::{Engine as _, engine::general_purpose::STANDARD};
use serde::{Deserialize, Serialize};
use std::{collections::BTreeMap, fs::File};

pub type Owner = (u32, u32);

pub struct Selection<'a> {
    pub qualification: &'a str,
    pub platform: &'a Platform,
    pub rego_sha256: &'a str,
    pub helper_sha256: &'a str,
}

impl Selection<'_> {
    pub fn check(&self, record: &Record, launch: &Launch) -> Result<(), String> {
        record.validate(
            self.qualification,
            self.platform,
            self.rego_sha256,
            self.helper_sha256,
        )?;
        if record.launch.helper_launch() != *launch {
            return Err("runtime record differs from the fixed PID 1 launch".into());
        }
        Ok(())
    }

    pub fn decode(&self, bytes: &[u8], launch: &Launch) -> Result<Record, String> {
        if bytes.is_empty() || bytes.len() > 1 << 20 {
            return Err("missing or unbounded runtime record".into());
        }
        let record = json::decode(bytes)?;
        self.check(&record, launch)?;
        Ok(record)
    }
}

pub struct Material {
    pub record: Record,
    pub files: BTreeMap<String, Vec<u8>>,
    pub boundary_env: Vec<Vec<u8>>,
}

impl Material {
    /// The caller has verified the projected qualification and its producer.
    pub fn read_pid1(
        launch: &Launch,
        release: &crate::qualification::Qualified,
    ) -> Result<Self, String> {
        let selection = release.selection();
        if std::process::id() != 1
            || unsafe { libc::geteuid() != 0 || libc::getegid() != 0 }
            || launch.protocol != crate::entry::PROTOCOL
        {
            return Err("runtime material requires the selected root PID 1".into());
        }
        launch.validate()?;
        if launch.qualification != selection.qualification
            || launch.helper_sha256 != selection.helper_sha256
        {
            return Err("mismatched runtime selection".into());
        }
        if unsafe { libc::prctl(libc::PR_SET_DUMPABLE, 0usize, 0usize, 0usize, 0usize) } < 0 {
            return Err(fs::errno());
        }
        let helper = fs::directory(mounts::HELPER, false)?;
        let file = installed::executable(
            &helper,
            b"yoloctl-openshell-helper",
            &launch.helper_sha256,
            (0, 0),
        )?;
        installed::verify_loader(&file, "static")?;
        use std::os::unix::fs::MetadataExt;
        let running = std::fs::metadata("/proc/self/exe").map_err(|e| e.to_string())?;
        let selected = file.metadata().map_err(|e| e.to_string())?;
        if (selected.dev(), selected.ino()) != (running.dev(), running.ino()) {
            return Err("PID 1 is outside its selected executable".into());
        }
        let native = fs::directory(mounts::NATIVE, false)?;
        let raw = fs::read_private(&native, "current.json", 0, 0, 1 << 20)?;
        let record = selection.decode(&raw, launch)?;
        mounts::verify(
            record.launch.workdir.as_bytes(),
            record.launch.workspace_read_only,
        )?;
        let mut material = Self::read_at(
            &native,
            &selection,
            launch,
            (0, 0),
            (record.launch.uid, record.launch.gid),
            (65534, 65534),
        )?;
        let parent = fs::directory(b"/.openshell", false)?;
        installed::verify_pair(
            &parent,
            &selection,
            &release.manifest,
            &material.files["supervisor/sandbox-policy.rego"],
            (0, 0),
        )?;
        use std::os::unix::ffi::OsStringExt;
        let entries: Vec<_> = std::env::vars_os()
            .map(|(key, value)| {
                let mut raw = key.into_vec();
                raw.push(b'=');
                raw.extend(value.into_vec());
                raw
            })
            .collect();
        material.boundary_env = environment::capture(entries.iter().map(Vec::as_slice))?;
        Ok(material)
    }

    pub fn read_at(
        root: &File,
        selection: &Selection<'_>,
        launch: &Launch,
        root_owner: Owner,
        boundary: Owner,
        supervisor: Owner,
    ) -> Result<Self, String> {
        let (uid, gid) = root_owner;
        fs::private_directory(root, uid, gid)?;
        let raw = fs::read_private(root, "current.json", uid, gid, 1 << 20)?;
        let record = selection.decode(&raw, launch)?;
        let generations = fs::private_child(root, b"generations", uid, gid)?;
        let generation = fs::private_child(&generations, record.generation.as_bytes(), uid, gid)?;
        let immutable = fs::read_private(&generation, "record.json", uid, gid, 1 << 20)?;
        if raw != immutable {
            return Err("selected runtime record differs from its immutable generation".into());
        }
        let mut files = BTreeMap::new();
        for (leaf, owner, names) in [
            ("boundary", boundary, BOUNDARY_FILES),
            ("supervisor", supervisor, SUPERVISOR_FILES),
            ("status", root_owner, &["activation.key"][..]),
        ] {
            let dir = fs::private_child(&generation, leaf.as_bytes(), owner.0, owner.1)?;
            for name in names {
                let body = fs::read_private(&dir, name, owner.0, owner.1, 1 << 20)?;
                let key = format!("{leaf}/{name}");
                if sha256(&body) != record.files[&key] {
                    return Err(
                        "runtime authority bytes differ from the selected generation".into(),
                    );
                }
                files.insert(key, body);
            }
            fs::close(dir)?;
        }
        if files["status/activation.key"].len() != 32 {
            return Err("invalid runtime activation key size".into());
        }
        workspace::validate(&record.launch, &files["supervisor/policy.yaml"])?;
        Ok(Self {
            record,
            files,
            boundary_env: Vec::new(),
        })
    }

    pub fn child_bytes(&self, role: Role) -> Result<Vec<u8>, String> {
        let names = child_files(role)?;
        let boundary_env = if role == Role::Boundary {
            environment::validate(&self.boundary_env)?;
            environment::child_strings(&self.boundary_env)
        } else {
            Vec::new()
        };
        let mut files = BTreeMap::new();
        for name in names {
            let key = format!("{}/{name}", role.name());
            let bytes = self.files.get(&key).ok_or("missing selected child file")?;
            if self.record.files.get(&key) != Some(&sha256(bytes)) {
                return Err("private child source differs from the selected runtime".into());
            }
            files.insert(key, STANDARD.encode(bytes));
        }
        #[derive(Serialize)]
        struct Payload<'a> {
            role: &'a str,
            record: &'a Record,
            files: BTreeMap<String, String>,
            #[serde(skip_serializing_if = "Vec::is_empty")]
            boundary_env: Vec<String>,
        }
        serde_json::to_vec(&Payload {
            role: role.name(),
            record: &self.record,
            files,
            boundary_env,
        })
        .map_err(|e| e.to_string())
    }
}

pub fn child_files(role: Role) -> Result<&'static [&'static str], String> {
    match role {
        Role::Supervisor => Ok(SUPERVISOR_FILES),
        Role::Boundary => Ok(BOUNDARY_FILES),
        Role::Runtime => Err("invalid private runtime child role".into()),
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Payload {
    role: String,
    record: Record,
    files: BTreeMap<String, String>,
    #[serde(default)]
    boundary_env: Vec<String>,
}

pub fn decode_child(
    raw: &[u8],
    role: Role,
    selection: &Selection<'_>,
    launch: &Launch,
) -> Result<Material, String> {
    let p: Payload = json::decode(raw)?;
    if p.role != role.name() {
        return Err("runtime child role differs from its inherited authority".into());
    }
    if role != Role::Boundary && !p.boundary_env.is_empty() {
        return Err("workload environment cannot enter the supervisor role".into());
    }
    let boundary_env: Vec<_> = p.boundary_env.into_iter().map(String::into_bytes).collect();
    environment::validate(&boundary_env)?;
    let names = child_files(role)?;
    selection.check(&p.record, launch)?;
    if names.len() != p.files.len() {
        return Err("runtime child has incomplete or excessive private authority".into());
    }
    let mut files = BTreeMap::new();
    for name in names {
        let key = format!("{}/{name}", role.name());
        let value = p.files.get(&key).ok_or("missing private child authority")?;
        let body = STANDARD.decode(value).map_err(|e| e.to_string())?;
        if body.is_empty()
            || body.len() > 1 << 20
            || p.record.files.get(&key) != Some(&sha256(&body))
        {
            return Err("runtime child authority differs from its selected role or hashes".into());
        }
        files.insert(key, body);
    }
    Ok(Material {
        record: p.record,
        files,
        boundary_env,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn child_sees_only_its_files_and_boundary_gets_image_env() {
        let mut r: Record = json::decode(include_bytes!("../tests/record.json")).unwrap();
        let launch = r.launch.helper_launch();
        let mut files = BTreeMap::new();
        for (key, hash) in &mut r.files {
            let bytes = format!("test material {key}").into_bytes();
            *hash = sha256(&bytes);
            files.insert(key.clone(), bytes);
        }
        r.launch.binding.policy_sha256 = r.files["supervisor/policy.yaml"].clone();
        r.generation = r.bound_generation().unwrap();
        let material = Material {
            record: r,
            files,
            boundary_env: vec![b"CUSTOM=fixture".to_vec()],
        };
        let selected = Selection {
            qualification: &launch.qualification,
            platform: &material.record.artifacts,
            rego_sha256: &material.record.files["supervisor/sandbox-policy.rego"],
            helper_sha256: &launch.helper_sha256,
        };
        for role in [Role::Boundary, Role::Supervisor] {
            let bytes = material.child_bytes(role).unwrap();
            let received = decode_child(&bytes, role, &selected, &launch).unwrap();
            assert_eq!(received.files.len(), child_files(role).unwrap().len());
            assert!(!received.files.contains_key("status/activation.key"));
            assert!(received.files.keys().all(|n| n.starts_with(role.name())));
            assert_eq!(!received.boundary_env.is_empty(), role == Role::Boundary);
            let other = if role == Role::Boundary {
                Role::Supervisor
            } else {
                Role::Boundary
            };
            assert!(decode_child(&bytes, other, &selected, &launch).is_err());
        }
    }
}
