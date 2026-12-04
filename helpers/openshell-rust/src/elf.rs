//! Inspect the loader contract recorded by the controller without executing the artifact.
use crate::fs::clean_absolute;
use elf::{ElfStream, abi, endian::LittleEndian, file::Class};
use std::collections::BTreeSet;
use std::error::Error;
use std::io::{Read, Seek};

#[cfg(target_arch = "aarch64")]
pub const ARCH: &str = "arm64";
#[cfg(target_arch = "x86_64")]
pub const ARCH: &str = "amd64";

pub fn loader(file: impl Read + Seek, arch: &str) -> Result<String, Box<dyn Error>> {
    let machine = match arch {
        "amd64" => abi::EM_X86_64,
        "arm64" => abi::EM_AARCH64,
        _ => return Err("unsupported Linux architecture".into()),
    };
    let mut elf = ElfStream::<LittleEndian, _>::open_stream(file)?;
    if elf.ehdr.class != Class::ELF64
        || elf.ehdr.e_machine != machine
        || !matches!(elf.ehdr.e_type, abi::ET_EXEC | abi::ET_DYN)
        || !matches!(elf.ehdr.osabi, abi::ELFOSABI_NONE | abi::ELFOSABI_LINUX)
    {
        return Err("wrong executable type or architecture".into());
    }
    let mut segments = elf.segments().iter().filter(|s| s.p_type == abi::PT_INTERP);
    let interpreter = segments.next().copied();
    if segments.next().is_some() {
        return Err("multiple ELF interpreters".into());
    }
    let interpreter = if let Some(ph) = interpreter {
        if !(2..=4096).contains(&ph.p_filesz) {
            return Err("invalid ELF interpreter length".into());
        }
        let name = std::ffi::CStr::from_bytes_with_nul(elf.segment_data(&ph)?)?.to_str()?;
        if !clean_absolute(name.as_bytes()) || name == "/" || name.contains([';', '\n', '\r', '\t'])
        {
            return Err("invalid ELF interpreter path".into());
        }
        Some(name.to_owned())
    } else {
        None
    };

    let mut needed = BTreeSet::new();
    if let Some(section) = elf
        .section_headers()
        .iter()
        .find(|s| s.sh_type == abi::SHT_DYNAMIC)
        .copied()
    {
        if section.sh_size % 16 != 0 {
            return Err("partial ELF64 dynamic entry".into());
        }
        let strings = *elf
            .section_headers()
            .get(section.sh_link as usize)
            .ok_or("missing dynamic string table")?;
        let offsets: Vec<_> = elf
            .dynamic()?
            .ok_or("missing dynamic data")?
            .iter()
            .filter(|tag| tag.d_tag == abi::DT_NEEDED)
            .map(|tag| tag.d_val())
            .collect();
        let names = elf.section_data_as_strtab(&strings)?;
        for offset in offsets {
            let name = names.get(offset.try_into()?)?;
            if name.is_empty()
                || name.len() > 256
                || name.contains(['/', ';', ',', '@', '\n', '\r', '\t'])
            {
                return Err("invalid ELF library name".into());
            }
            needed.insert(name.to_owned());
        }
    }
    let Some(interpreter) = interpreter else {
        return if needed.is_empty() {
            Ok("static".into())
        } else {
            Err("ELF dependencies require an interpreter".into())
        };
    };

    let (symbols, _) = elf
        .dynamic_symbol_table()?
        .ok_or("missing dynamic symbols")?;
    let imports: Vec<_> = symbols
        .iter()
        .enumerate()
        .filter_map(|(i, s)| {
            (s.st_shndx == abi::SHN_UNDEF && s.st_bind() == abi::STB_GLOBAL).then_some(i)
        })
        .collect();
    let mut versions = BTreeSet::new();
    if let Some(table) = elf.symbol_version_table()? {
        for i in imports {
            if let Some(req) = table.get_requirement(i)? {
                if req.file.contains([';', ',', '\n', '\r', '\t'])
                    || req.name.contains([';', ',', '\n', '\r', '\t'])
                {
                    return Err("invalid ELF version requirement".into());
                }
                if !req.name.is_empty() {
                    versions.insert(format!("{}@{}", req.file, req.name));
                }
            }
        }
    }
    Ok(format!(
        "interpreter={interpreter};needed={};versions={}",
        needed.into_iter().collect::<Vec<_>>().join(","),
        versions.into_iter().collect::<Vec<_>>().join(",")
    ))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    #[ignore = "the controller supplies a binary and its production loader contract"]
    fn selected_loader() {
        let file = std::fs::File::open(std::env::var_os("YOLOCTL_TEST_ELF").unwrap()).unwrap();
        std::fs::write("rust-result", loader(file, ARCH).unwrap()).unwrap();
    }
}
