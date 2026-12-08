"""Kernel provenance, confinement config and live-gate selection regressions."""
import gzip
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location("linux7", Path(__file__).with_name("linux7.py"))
linux7 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(linux7)


class Linux7Tests(unittest.TestCase):
    def setUp(self):
        self.inputs = linux7.load_inputs()
        self.config = '\n'.join(
            [f'CONFIG_{name}=y' for name in self.inputs.KERNEL_EXTRAS]
            + [f'# CONFIG_{name} is not set' for name in self.inputs.KERNEL_DISABLED]
            + ['CONFIG_LSM="landlock,lockdown,yama"']) + '\n'

    def fixture(self, root):
        # A kernel build folder and, beside it, the bundled form of the same kernel.
        (root / 'kernel').write_bytes(b'candidate-kernel')
        (root / 'kernel-linux-amd64.gz').write_bytes(gzip.compress(b'candidate-kernel', mtime=0))
        (root / 'kernel.config').write_text(self.config)
        manifest = {
            'inputs': {name: dict(self.inputs.PINS[name]) for name in sorted(self.inputs.KERNEL_INPUTS)},
            'enabled': self.inputs.KERNEL_EXTRAS, 'disabled': self.inputs.KERNEL_DISABLED,
            'kernel_sha256': self.inputs.digest(root / 'kernel'),
            'config_sha256': self.inputs.digest(root / 'kernel.config'),
        }
        (root / 'kernel.json').write_text(json.dumps(manifest))
        return manifest

    def test_qualification_matches_bundled_production_recipe(self):
        spec = importlib.util.spec_from_file_location('production_inputs',
                        linux7.REPO / 'assets/vm/firecracker/inputs.py')
        production = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(production)
        self.assertEqual(production.PINS[linux7.SOURCE], linux7.SOURCE_PIN)
        self.assertEqual(production.KERNEL_INPUTS, {linux7.SOURCE, linux7.CONFIG})
        self.assertEqual(production.KERNEL_DISABLED, self.inputs.KERNEL_DISABLED)
        self.assertIn('PSI', self.inputs.KERNEL_EXTRAS)
        self.assertIn('PSI_DEFAULT_DISABLED', self.inputs.KERNEL_DISABLED)

    def test_missing_runtime_requirements_fail_before_compilation(self):
        linux7.validate_config(self.config, self.inputs)
        for option in ['SECCOMP_FILTER', 'MEMCG', 'CGROUP_PIDS', 'FUSE_FS',
                       'VIRTIO_BLK', 'VIRTIO_VSOCKETS', 'SECURITY_LANDLOCK', 'NFT_REJECT_INET',
                       'BPF_SYSCALL', 'BPF_JIT', 'BPF_EVENTS', 'PERF_EVENTS',
                       'KPROBE_EVENTS', 'UPROBE_EVENTS', 'FTRACE_SYSCALLS',
                       'TRACEPOINTS', 'DEBUG_INFO_DWARF4', 'DEBUG_INFO_BTF']:
            with self.subTest(option=option), self.assertRaisesRegex(RuntimeError, option):
                linux7.validate_config(self.config.replace(f'CONFIG_{option}=y', f'CONFIG_{option}=m'), self.inputs)
        with self.assertRaisesRegex(RuntimeError, 'activate Landlock'):
            linux7.validate_config(self.config.replace('"landlock,', '"notlandlock,'), self.inputs)
        with self.assertRaisesRegex(RuntimeError, 'PSI_DEFAULT_DISABLED'):
            linux7.validate_config(self.config.replace('# CONFIG_PSI_DEFAULT_DISABLED is not set',
                                                      'CONFIG_PSI_DEFAULT_DISABLED=y'), self.inputs)
        with self.assertRaisesRegex(RuntimeError, 'DEBUG_INFO_NONE'):
            linux7.validate_config(self.config.replace('# CONFIG_DEBUG_INFO_NONE is not set',
                                                      'CONFIG_DEBUG_INFO_NONE=y'), self.inputs)

    def test_nested_kvm_must_be_built_in(self):
        lines = self.config.splitlines(keepends=True)
        for option in ['VIRTUALIZATION', 'KVM', 'KVM_INTEL', 'KVM_AMD']:
            enabled = f'CONFIG_{option}=y\n'
            for change, config in [
                    ('absent', ''.join(line for line in lines if line != enabled)),
                    ('module', ''.join(f'CONFIG_{option}=m\n' if line == enabled else line for line in lines))]:
                with self.subTest(option=option, change=change), \
                        self.assertRaisesRegex(RuntimeError, rf'lacks {option}$'):
                    linux7.validate_config(config, self.inputs)

    def test_artifact_and_recipe_mismatch_are_rejected(self):
        for change in ['kernel', 'config', 'source', 'options']:
            with self.subTest(change=change), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp).resolve()
                manifest = self.fixture(root)
                linux7.verify_kernel(root, self.inputs)
                linux7.verify_bundled(self.inputs, root)
                if change == 'kernel':
                    (root / 'kernel').write_bytes(b'other kernel')
                    (root / 'kernel-linux-amd64.gz').write_bytes(gzip.compress(b'other kernel', mtime=0))
                elif change == 'config':
                    (root / 'kernel.config').write_text(self.config + '# changed\n')
                elif change == 'source':
                    manifest['inputs'][linux7.SOURCE]['sha256'] = '0' * 64
                else:
                    manifest['enabled'] = []
                (root / 'kernel.json').write_text(json.dumps(manifest))
                with self.assertRaisesRegex(RuntimeError, 'pinned Linux 7'):
                    linux7.verify_kernel(root, self.inputs)
                with self.assertRaisesRegex(RuntimeError, 'pinned Linux 7'):
                    linux7.verify_bundled(self.inputs, root)

    def test_live_gate_selects_no_image_and_requires_the_release(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            self.fixture(root)
            cli = root / 'yoloctl'
            cli.write_bytes(b'fixture')
            args = SimpleNamespace(output=str(root / 'trial'), yoloctl=str(cli))
            with mock.patch.object(self.inputs, 'require_platform'), mock.patch.object(self.inputs, 'run') as run:
                with mock.patch.dict('os.environ', {'SMOKE_VM_IMAGE': '/old', 'SMOKE_UPDATE_VM_IMAGE': '/old',
                                                   'SMOKE_IMPORT_BACKEND': 'lima', 'SMOKE_WORKDIR': '/other/project',
                                                   'SMOKE_CLEANUP_FAILED': '1', 'SMOKE_PRESERVE_SPACE': '1'}):
                    linux7.smoke(args, self.inputs, root)
            env = run.call_args.kwargs['env']
            # The CLI under test assembles every image with the kernel it embeds;
            # linux7.sh compares that kernel with the one checked here.
            self.assertNotIn('SMOKE_VM_IMAGE', env)
            self.assertEqual(env['SMOKE_EXPECT_KERNEL_SHA256'], self.inputs.digest(root / 'kernel'))
            self.assertNotIn('SMOKE_UPDATE_VM_IMAGE', env)
            self.assertEqual(env['SMOKE_IMPORT_BACKEND'], 'firecracker')
            self.assertEqual(env['SMOKE_EXPECT_KERNEL_RELEASE'], linux7.VERSION)
            self.assertEqual(env['SMOKE_WORKDIR'], str(root / 'trial/workdir'))
            self.assertNotIn('SMOKE_CLEANUP_FAILED', env)
            self.assertNotIn('SMOKE_PRESERVE_SPACE', env)
            # A retry cannot overwrite an existing fixture, including a running VM.
            with mock.patch.object(self.inputs, 'require_platform'), self.assertRaises(FileExistsError):
                linux7.smoke(args, self.inputs, root)
            # A bundled kernel that does not match the recipe stops the gate before it starts.
            (root / 'kernel-linux-amd64.gz').write_bytes(gzip.compress(b'other kernel', mtime=0))
            args.output = str(root / 'second-trial')
            with mock.patch.object(self.inputs, 'require_platform'), mock.patch.object(self.inputs, 'run') as run, \
                    self.assertRaisesRegex(RuntimeError, 'pinned Linux 7'):
                linux7.smoke(args, self.inputs, root)
            run.assert_not_called()
            self.assertFalse((root / 'second-trial').exists())

    def test_live_gate_refuses_a_space_that_boots_another_kernel(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            images = root / 'config/yoloctl/vm-images/firecracker'
            plain, quoted = images / 'selected', images / "trial #1's image"
            bootstrap = root / 'home/spaces/smoke-linux7/space.yaml'
            bootstrap.parent.mkdir(parents=True)
            cli = root / 'yoloctl'
            # The space reports the expected release, so only the digest differs.
            cli.write_text('#!/bin/sh\ncase "$*" in\n  "space start smoke-linux7") exit 0 ;;\n'
                           f'  "space ssh smoke-linux7 -- uname -r") echo {linux7.VERSION} ;;\n  *) exit 37 ;;\nesac\n')
            cli.chmod(0o755)
            env = dict(os.environ, YOLOCTL=str(cli), SMOKE_SPACE='smoke-linux7', SMOKE_CONFIG_ROOT=str(root / 'home'),
                       SMOKE_EXPECT_KERNEL_RELEASE=linux7.VERSION, SMOKE_EXPECT_KERNEL_SHA256='a' * 64)
            # Each image line exactly as strictyaml.Marshal writes it: a path with
            # " #" is single-quoted, with its apostrophe doubled.
            for name, image, line, kernel_sha256, ok in [
                    ('plain path', plain, f'    image: {plain}', 'a' * 64, True),
                    ('quoted path', quoted, "    image: '" + str(quoted).replace("'", "''") + "'", 'a' * 64, True),
                    ('another kernel', plain, f'    image: {plain}', 'b' * 64, False)]:
                with self.subTest(name):
                    image.mkdir(parents=True, exist_ok=True)
                    (image / 'image.json').write_text(json.dumps({'schema': 1, 'kernel_sha256': kernel_sha256}))
                    bootstrap.write_text(f'name: smoke-linux7\nvm:\n    backend: firecracker\n{line}\n'
                                         '    cpus: 4\n    memory: 4GiB\nimage_update:\n    previous: /elsewhere\n')
                    result = subprocess.run(
                        ['bash', '-euo', 'pipefail', '-c', 'source "$1"; smoke_ensure_space; smoke_expect_image_kernel',
                         'test', str(linux7.REPO / 'scripts/smoke/common.sh')],
                        env=env, capture_output=True, text=True, timeout=300)
                    if ok:
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertEqual(result.stdout.splitlines()[-1], str(image))
                    else:
                        self.assertEqual(result.returncode, 1, result.stderr)
                        self.assertIn(f'boots kernel {"b" * 64}, not the checked {"a" * 64}', result.stderr)
                        self.assertIn('build the CLI from this tree and pass it with --yoloctl', result.stderr)

if __name__ == '__main__':
    unittest.main()
