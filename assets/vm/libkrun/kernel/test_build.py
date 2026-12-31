"""Configuration checks without a compiler or VM."""
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import build


class ConfigTest(unittest.TestCase):
    def test_builder_tools(self):
        names = set()
        for arch, prefix in [("amd64", "x86_64-linux-gnu-"), ("arm64", "aarch64-linux-gnu-")]:
            with self.subTest(arch=arch), tempfile.TemporaryDirectory() as tmp:
                pins = {}
                for name in (prefix + "gcc-13", prefix + "ld", prefix + "objcopy", "pahole"):
                    tool = Path(tmp) / name
                    if name == "x86_64-linux-gnu-ld":
                        tool.symlink_to(name + ".bfd")
                    tool.write_text(name)
                    tool.chmod(0o700)
                    pins[name] = build.sha(tool)
                names.update(pins)
                with patch.dict(os.environ, PATH=tmp), patch.dict(
                        build.PINS, tools={"linux/arm64": pins}):
                    self.assertEqual(build.verify_tools(arch), (prefix, prefix + "gcc-13"))
                    for name in sorted(pins):
                        with self.subTest(name=name), patch.dict(pins):
                            del pins[name]
                            with self.assertRaisesRegex(ValueError, name):
                                build.verify_tools(arch)
                            pins[name] = "0" * 64
                            with self.assertRaisesRegex(ValueError, name):
                                build.verify_tools(arch)
                    with patch.dict(os.environ, PATH=str(Path(tmp) / "missing")):
                        with self.assertRaisesRegex(ValueError, prefix + "gcc-13"):
                            build.verify_tools(arch)
        self.assertEqual(set(build.PINS["tools"]["linux/arm64"]), names)

    def test_guest_requirements(self):
        for arch, console in [("amd64", "SERIAL_8250_CONSOLE"), ("arm64", "VIRTIO_CONSOLE")]:
            with self.subTest(arch=arch):
                yes, _ = build.options(arch)
                text = 'CONFIG_LSM="landlock,bpf"\n' + "".join(f"CONFIG_{s}=y\n" for s in yes)
                build.validate(text, arch)
                for name in [console, "VIRTIO_FS", "FUSE_VDAX", "VIRTIO_VSOCKETS",
                             "NF_TABLES_INET", "DEBUG_INFO_BTF"]:
                    with self.assertRaisesRegex(ValueError, name):
                        build.validate(text.replace(f"CONFIG_{name}=y", f"CONFIG_{name}=m"), arch)
                with self.assertRaisesRegex(ValueError, "PSI_DEFAULT_DISABLED"):
                    build.validate(text + "CONFIG_PSI_DEFAULT_DISABLED=y\n", arch)
                with self.assertRaisesRegex(ValueError, "landlock"):
                    build.validate(text.replace("landlock,", ""), arch)


if __name__ == "__main__":
    unittest.main()
