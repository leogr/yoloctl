package rusthelperinputs

import (
	"testing"
	"testing/fstest"
)

func TestSourceAndLockInvalidateTheirOwnIdentity(t *testing.T) {
	tree := fstest.MapFS{
		"src/lib.rs":       {Data: []byte("original")},
		"Cargo.toml":       {Data: []byte("manifest")},
		"build.rs":         {Data: []byte("recipe")},
		"build-release.py": {Data: []byte("builder")},
		"rustc-remap.py":   {Data: []byte("compiler paths")},
		"Cargo.lock":       {Data: []byte("lock")},
	}
	tree[launcherPath] = &fstest.MapFile{Data: []byte("first launcher")}
	id := func() Identity {
		t.Helper()
		value, err := identify(tree)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	for _, name := range []string{"build-release.py", "rustc-remap.py"} {
		before := id()
		tree[name].Data = append(tree[name].Data, ' ')
		after := id()
		if before.SourceSHA256 == after.SourceSHA256 || before.DependenciesSHA256 != after.DependenciesSHA256 {
			t.Fatalf("release recipe %s did not invalidate only the source identity", name)
		}
	}
	original := id()
	tree["tests/peer.rs"] = &fstest.MapFile{Data: []byte("fixture")}
	tree["target/output"] = &fstest.MapFile{}
	if id() != original {
		t.Fatal("fixture or output entered production identity")
	}
	tree["src/policy.rs"] = &fstest.MapFile{Data: []byte("policy")}
	source := id()
	if source.SourceSHA256 == original.SourceSHA256 || source.DependenciesSHA256 != original.DependenciesSHA256 {
		t.Fatal("wrong source identity change")
	}
	tree[launcherPath].Data = []byte("new launcher")
	changedLauncher := id()
	if changedLauncher.SourceSHA256 == source.SourceSHA256 || changedLauncher.DependenciesSHA256 != source.DependenciesSHA256 {
		t.Fatal("launcher did not affect only the source identity")
	}
	tree["Cargo.lock"].Data = []byte("updated lock")
	updated := id()
	if updated.SourceSHA256 != changedLauncher.SourceSHA256 || updated.DependenciesSHA256 == source.DependenciesSHA256 {
		t.Fatal("wrong lock identity change")
	}
}
