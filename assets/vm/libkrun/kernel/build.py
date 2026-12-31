"""Offline maintainer build of the Linux guest. No VM or installation."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess

HERE = Path(__file__).resolve().parent
PINS = json.loads((HERE / "inputs.json").read_text())

# The ordinary guest needs inet nftables, Landlock, BTF, pressure telemetry
# and the container stack even when only a single box is being started.
COMMON = """
64BIT ACPI PCI VIRTUALIZATION KVM SERIAL_8250_CONSOLE
VIRTIO_MMIO VIRTIO_BLK VIRTIO_NET VIRTIO_VSOCKETS HW_RANDOM_VIRTIO
DEVTMPFS PROC_FS SYSFS TMPFS UNIX EXT4_FS BLK_DEV_LOOP OVERLAY_FS
FUSE_FS VIRTIO_FS DAX FS_DAX FUSE_VDAX
TUN NAMESPACES USER_NS PID_NS NET_NS VETH BRIDGE
CGROUPS MEMCG CGROUP_PIDS CGROUP_SCHED FAIR_GROUP_SCHED CFS_BANDWIDTH BLK_CGROUP PSI
SECCOMP SECCOMP_FILTER SECURITY SECURITY_LANDLOCK IKCONFIG IKCONFIG_PROC
INET IPV6 NETFILTER NETFILTER_ADVANCED NF_CONNTRACK NF_NAT
NF_TABLES NF_TABLES_IPV4 NF_TABLES_IPV6 NF_TABLES_INET NFT_CT NFT_NAT
NFT_REJECT NFT_REJECT_INET NFT_REJECT_IPV4 NFT_REJECT_IPV6
NFT_LOG NFT_LIMIT NF_LOG_SYSLOG NFT_MASQ NFT_REDIR NFT_FIB_IPV4 NFT_FIB_IPV6 NFT_FIB_INET
NETFILTER_XTABLES NETFILTER_XT_MATCH_COMMENT NETFILTER_XT_MATCH_MARK
NETFILTER_XT_MATCH_MULTIPORT NETFILTER_XT_MATCH_STATISTIC NETFILTER_XT_MATCH_STATE
NETFILTER_XT_MATCH_LIMIT NETFILTER_XT_TARGET_MARK NETFILTER_XT_TARGET_TCPMSS
BPF BPF_SYSCALL BPF_JIT BPF_EVENTS PERF_EVENTS KPROBES KPROBE_EVENTS UPROBES
UPROBE_EVENTS FTRACE FTRACE_SYSCALLS TRACEPOINTS DEBUG_INFO_DWARF4 DEBUG_INFO_BTF
""".split()
EXTRA = {
    "amd64": "X86_64 KVM_GUEST KVM_INTEL KVM_AMD VIRTIO_MMIO_CMDLINE_DEVICES X86_MPPARSE",
    "arm64": "ARM64 ARM64_4K_PAGES ARM_GIC_V2M ARM_GIC_V3_ITS OF PCI_HOST_GENERIC "
             "RTC_DRV_PL031 SERIAL_OF_PLATFORM VIRTIO_CONSOLE VIRTIO_PCI",
}
OFF = ["DEBUG_INFO_NONE", "PSI_DEFAULT_DISABLED", "LOCALVERSION_AUTO", "BPF_PRELOAD"]


def sha(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def verify(path, expected):
    if sha(path) != expected:
        raise ValueError(f"{path} differs from inputs.json, supply the pinned file")


def options(arch):
    return COMMON + EXTRA[arch].split(), OFF + (["PVH"] if arch == "amd64" else [])


def release(plain):
    return "7.4.0" if plain else "7.4.0-folder-locks"


def validate(text, arch):
    config = dict(line.split("=", 1) for line in text.splitlines() if line.startswith("CONFIG_"))
    yes, no = options(arch)
    bad = [name for name in yes if config.get("CONFIG_" + name) != "y"]
    bad += [name for name in no if config.get("CONFIG_" + name, "n") != "n"]
    if "landlock" not in config.get("CONFIG_LSM", "").strip('"').split(","):
        bad.append("LSM:landlock")
    if bad:
        raise ValueError("check the resolved guest settings for " + ", ".join(bad))


def verify_tools(arch):
    prefix = "x86_64-linux-gnu-" if arch == "amd64" else "aarch64-linux-gnu-"
    cc = prefix + "gcc-13"
    pins = PINS.get("tools", {}).get("linux/arm64", {})
    for name in (cc, prefix + "ld", prefix + "objcopy", "pahole"):
        if name not in pins:
            raise ValueError(f"restore the Linux arm64 pin for {name} in inputs.json")
        exe = shutil.which(name)
        if not exe:
            raise ValueError(f"put the pinned {name} on PATH")
        verify(Path(exe), pins[name])
    return prefix, cc


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arch", choices=EXTRA)
    parser.add_argument("archive", type=Path)
    parser.add_argument("base", type=Path)
    parser.add_argument("out", type=Path)
    parser.add_argument("-j", type=int, default=1)
    parser.add_argument("--plain", action="store_true",
                        help="leave out fuse.patch, for comparisons only: this engine's shared folders need it")
    args = parser.parse_args()
    if platform.system() != "Linux" or platform.machine() != "aarch64" or os.geteuid() == 0:
        parser.error("build as a regular user on Linux arm64 with the pinned tools")
    if args.j < 1:
        parser.error("use a positive job count")

    arch = args.arch
    try:
        prefix, cc = verify_tools(arch)
    except ValueError as err:
        parser.error(str(err))
    x86 = arch == "amd64"
    verify(args.archive, PINS["source"]["sha256"])
    verify(args.base, PINS[arch]["config"]["sha256"])

    out = args.out.resolve()
    out.mkdir(mode=0o700)
    src, obj = out / "linux-7.4", out / "build"
    obj.mkdir()
    subprocess.run(["tar", "--no-same-owner", "-xf", args.archive, "-C", out], check=True)
    if not args.plain:
        subprocess.run(["patch", "-d", src, "-p1", "--fuzz=0", "-i", HERE / "fuse.patch"], check=True)
    config = obj / ".config"
    shutil.copyfile(args.base, config)
    edit = [src / "scripts/config", "--file", config, "--set-str", "LOCALVERSION",
            release(args.plain).removeprefix("7.4.0")]
    yes, no = options(arch)
    for name in yes:
        edit.extend(["--enable", name])
    for name in no:
        edit.extend(["--disable", name])
    subprocess.run(edit, check=True)

    flags = f"-ffile-prefix-map={src}=/src -ffile-prefix-map={obj}=/build"
    env = dict(os.environ, LC_ALL="C", KBUILD_BUILD_USER="builder", KBUILD_BUILD_HOST="linux",
               KBUILD_BUILD_TIMESTAMP="2026-12-20 00:00:00 UTC", KBUILD_BUILD_VERSION="1",
               KCFLAGS=flags, KAFLAGS=flags)
    make = ["make", "-C", src, f"O={obj}", "ARCH=x86" if x86 else "ARCH=arm64",
            f"CC={cc}", f"CROSS_COMPILE={prefix}", "PAHOLE=pahole",
            "PAHOLE_FLAGS=" + PINS["pahole_flags"], "LOCALVERSION="]
    subprocess.run([*make, "olddefconfig"], env=env, check=True)
    validate(config.read_text(), arch)
    subprocess.run([*make, f"-j{args.j}", "vmlinux" if x86 else "Image"], env=env, check=True)
    if (obj / "include/config/kernel.release").read_text().strip() != release(args.plain):
        raise ValueError(f"expected the release {release(args.plain)}, use the pinned Linux 7.4 archive")
    validate(config.read_text(), arch)

    kernel = out / "kernel"
    elf = kernel if x86 else obj / "vmlinux"
    if x86:
        subprocess.run([prefix + "objcopy", "--strip-debug", obj / "vmlinux", kernel], check=True)
    else:
        shutil.copyfile(obj / "arch/arm64/boot/Image", kernel)
    sections = subprocess.check_output([prefix + "readelf", "-SW", elf], text=True)
    if ".BTF " not in sections or (x86 and ".debug_info " in sections):
        raise ValueError("check pahole and objcopy, the guest must retain BTF")
    shutil.copyfile(config, out / "kernel.config")
    with (out / "SHA256SUMS").open("x") as sums:
        for name in ["kernel", "kernel.config"]:
            print(sha(out / name), " ", name, sep="", file=sums)


if __name__ == "__main__":
    main()
