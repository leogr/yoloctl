//go:build linux && amd64

package firecracker

import (
	"slices"
	"strings"
	"testing"
)

func TestAssemblyDropsOnlyRetiredOpenShellFiles(t *testing.T) {
	tree := imageTree{}
	for _, name := range []string{"opt/openshell", "opt/openshell/bin", "opt/openshell/bin/openshell-sandbox", "etc/yoloctl/sandbox-policy.rego", "opt/openshell-other/keep", "etc/yoloctl/keep", "opt/yoloctl/keep", "var/lib/yoloctl/account-state/keep"} {
		tree.put(name, 0644, []byte("original"))
	}
	tree.dropLegacyOpenShell()
	for _, name := range []string{"opt/openshell", "opt/openshell/bin", "opt/openshell/bin/openshell-sandbox", "etc/yoloctl/sandbox-policy.rego"} {
		if _, ok := tree[name]; ok {
			t.Fatal("retired artifact survived", name)
		}
	}
	for _, name := range []string{"opt/openshell-other/keep", "etc/yoloctl/keep", "opt/yoloctl/keep", "var/lib/yoloctl/account-state/keep"} {
		if _, ok := tree[name]; !ok {
			t.Fatal("unrelated virtual image input removed", name)
		}
	}
	if imageRecipeVersion < 4 {
		t.Fatal("assembly change did not invalidate old automatic cache")
	}
}

// Python and the files that run only with it leave the assembled image, from
// the base and from the pinned packages; every other file stays.
func TestAssemblyDropsPython(t *testing.T) {
	tree := imageTree{}
	gone := append([]string{
		"usr/bin/python3", "usr/bin/python3.12", "usr/lib/python3.12/os.py", "usr/lib/python3.12/lib-dynload/_json.cpython-312-x86_64-linux-gnu.so",
		"usr/lib/python3/dist-packages/requests/__init__.py", "usr/local/lib/python3.12/dist-packages", "etc/python3.12/sitecustomize.py",
		"usr/share/python3/py3versions.py", "usr/share/gcc/python/libstdcxx/v6/printers.py", "usr/lib/binfmt.d/python3.12.conf",
		"usr/share/lintian/overrides/libpython3.12-stdlib", "usr/share/apport/package-hooks/udev.py",
		"usr/share/apport/package-hooks/source_sudo.py", "usr/share/gdb/auto-load/usr/lib/x86_64-linux-gnu/libstdc++.so.6.0.33-gdb.py",
		"usr/share/hooks.py", "usr/share/hooks.py/inner",
	}, pythonDependents...)
	kept := []string{"usr/bin/fio", "usr/sbin/ip", "usr/bin/ssh", "usr/lib/x86_64-linux-gnu/libstdc++.so.6.0.33", "usr/share/gdb/auto-load/usr/lib/x86_64-linux-gnu/other-gdb.sh", "etc/update-motd.d/50-motd-news",
		"usr/share/apport/package-hooks", "usr/share/doc/socat/notes.py.gz"}
	for _, name := range append(slices.Clone(gone), kept...) {
		tree.put(name, 0644, []byte("original"))
	}
	tree.dropPython()
	for name := range tree {
		if strings.Contains(name, "python") || strings.HasSuffix(name, ".py") || slices.Contains(gone, name) {
			t.Fatal("Python survived the assembly:", name)
		}
	}
	for _, name := range kept {
		if _, ok := tree[name]; !ok {
			t.Fatal("unrelated file removed:", name)
		}
	}
	if imageRecipeVersion < 5 {
		t.Fatal("assembly change did not invalidate old automatic cache")
	}
}
