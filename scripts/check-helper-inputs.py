#!/usr/bin/env python3
"""Explicit maintenance check of compiled helper inputs, never an installer.

Uses Go's real package selection to audit the hand-maintained embedded closure.
With --mutations, plain go build (without make/generate) must observe an added
helper production file and preserve identity across an unrelated CLI edit.
All mutated files live in one new private temporary source copy.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

from openshell_go_source import staged_source

ROOT = Path(__file__).resolve().parent.parent


def run(root, *args, env=None):
    selected = dict(os.environ)
    selected.update(GOFLAGS='', GOWORK='off', GOENV='off', GOTOOLCHAIN='local', CGO_ENABLED='0')
    for key in ('GOOS', 'GOARCH', 'GOEXPERIMENT', 'GOAMD64', 'GOARM64', 'GOFIPS140', 'GODEBUG'):
        selected.pop(key, None)
    if env:
        selected.update(env)
    result = subprocess.run(args, cwd=root, env=selected, capture_output=True, text=True, timeout=300)
    if result.returncode:
        raise ValueError(f'{args[0]} helper input check failed ({result.returncode}): {result.stderr[-4000:]}')
    return result.stdout


def json_stream(text):
    decoder = json.JSONDecoder()
    while text.strip():
        text = text.lstrip()
        value, size = decoder.raw_decode(text)
        yield value
        text = text[size:]


def packages(root, arch):
    return list(json_stream(run(root, 'go', 'list', '-deps', '-json', './cmd/yoloctl-openshell-helper', env={'GOOS': 'linux', 'GOARCH': arch})))


def identity(root):
    return json.loads(run(root, 'go', 'run', '-buildvcs=false', './scripts/openshell-helper-inputs.go'))


def producer_inputs(root):
    recipe = json.loads((root / 'scripts/openshell-helper-recipe.json').read_bytes())
    actual = identity(root)
    closure = {}
    for arch in recipe['architectures']:
        selected = packages(root, arch)
        modules = sorted({p['Module']['Path'] for p in selected if not p.get('Standard') and p.get('Module', {}).get('Path') != 'github.com/leogr/yoloctl'})
        if modules != recipe['modules']:
            raise ValueError(f'{arch}: actual helper dependency closure differs: {modules}')
        local = []
        for p in selected:
            if p.get('Module', {}).get('Path') != 'github.com/leogr/yoloctl':
                continue
            directory = Path(p['Dir']).resolve()
            if not directory.is_relative_to(root):
                raise ValueError('helper local dependency is outside the selected checkout')
            relative = directory.relative_to(root)
            # The runtime source walker independently follows all imports and
            # refuses any internal package absent from the embedding patterns.
            names = set(p.get('GoFiles', []) + p.get('CgoFiles', []) + p.get('SFiles', []) + p.get('HFiles', []) + p.get('SysoFiles', []))
            local.extend(str(relative / name) for name in names)
        closure[arch] = sorted(local)
    return {'inputs': actual, 'actual_local_build_inputs': closure, 'mutations': 'NOT RUN'}


def copy_controller_inputs(root, target):
    # Ask Go for the actual source and embed closure, including any selection
    # already on disk. No make target or release generator runs in this copy.
    command = 'scripts/openshell-helper-inputs.go'
    fields = 'Dir,GoFiles,EmbedFiles,CgoFiles,SFiles,HFiles,SysoFiles'
    packages = json_stream(run(root, 'go', 'list', '-deps', '-json=' + fields, './' + command))
    names = {Path(command), Path('go.mod'), Path('go.sum')}
    for package in packages:
        directory = Path(package['Dir'])
        if not directory.is_relative_to(root):
            continue
        for key in fields.split(',')[1:]:
            names.update((directory / f).relative_to(root) for f in package.get(key, []))
    for name in sorted(names):
        (target / name).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(root / name, target / name)


def check(root, mutations=False):
    with staged_source(root / 'helpers/openshell-go/_src') as module:
        result = producer_inputs(module)
    baseline = result['inputs']
    if identity(root) != baseline:
        raise ValueError('controller and isolated helper identify different Go inputs')
    if not mutations:
        return result
    with tempfile.TemporaryDirectory(prefix='yoloctl-helper-inputs-') as temporary:
        target = Path(temporary) / 'source'
        copy_controller_inputs(root, target)
        inspector = Path(temporary) / 'inspector'
        source = target / 'helpers/openshell-go/_src'
        qualified = (target / 'internal/nativeartifacts/embedded/selection/manifest.json').is_file()

        def compiled():
            run(target, 'go', 'build', '-buildvcs=false', '-o', str(inspector), './scripts/openshell-helper-inputs.go')
            actual = json.loads(run(target, str(inspector)))
            current = None
            if qualified:
                check = subprocess.run([inspector, '--check-current'], capture_output=True, text=True)
                if check.returncode not in (0, 1):
                    raise ValueError(f'Go qualification check failed: {check.returncode} {check.stderr}')
                current = check.returncode == 0
            return actual, current

        # A previous release may still be selected while we build the next one.
        # Removing a mutation must restore both the identity and the allocation result.
        original = compiled()
        original_inputs, initially_current = original
        if original_inputs != baseline:
            raise ValueError('plain build from copied controller inputs differs')
        for package in ('openshell', 'operator'):
            added = source / 'internal' / package / 'qualification_added_linux.go'
            added.write_text(f'package {package}\nconst qualificationMutation = 1\n')
            changed, accepts_added = compiled()
            added.write_text(f'package {package}\nconst qualificationMutation = 2\n')
            edited, accepts_edited = compiled()
            added.unlink()
            if initially_current and (accepts_added or accepts_edited):
                raise ValueError(f'current Go qualification accepted changed {package} inputs')
            if baseline == changed or edited in (baseline, changed) or compiled() != original:
                raise ValueError(f'plain controller build missed a {package} source mutation')
        # These files are part of the controller build. Only changes inside
        # the Go producer may change its identity or invalidate its selection.
        for name in ('internal/openshell/release.go', 'helpers/openshell-rust/src/lib.rs',
                     'assets/native_openshell.go', 'internal/openshellrelease/release.go'):
            with (target / name).open('a') as f:
                f.write('\n// outside the Go helper build\n')
            if compiled() != original:
                raise ValueError(f'{name} changed the Go helper identity')
        # A local replacement in the parent changes the controller's linked
        # build info without downloading an alternative dependency version.
        module = 'golang.org/x/mod'
        location = run(root, 'go', 'list', '-m', '-f', '{{.Dir}}', module).strip()
        run(target, 'go', 'mod', 'edit', f'-replace={module}={location}')
        if compiled() != original:
            raise ValueError('a controller module replacement changed the Go helper identity')
        result['qualified_selection_checked'] = qualified
        result['selection_current_at_baseline'] = initially_current
        result['mutations'] = 'PASS: plain build binds helper additions and edits and ignores controller and Rust changes'
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mutations', action='store_true')
    parser.add_argument('--root', type=Path, default=ROOT)
    args = parser.parse_args()
    try:
        result = check(args.root.resolve(strict=True), args.mutations)
    except (OSError, ValueError, subprocess.TimeoutExpired) as error:
        parser.exit(1, f'OpenShell helper input check FAILED: {error}\n')
    print(json.dumps(result, indent=2, sort_keys=True))


if __name__ == '__main__':
    main()
