package agentprofile

import (
	"bytes"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/leogr/yoloctl/internal/imagename"
)

func TestBuiltinNames(t *testing.T) {
	names, err := BuiltinNames()
	if err != nil {
		t.Fatalf("BuiltinNames: %v", err)
	}
	if want := []string{"agy", "claude", "codex", "opencode", "pi"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("BuiltinNames = %v, want %v", names, want)
	}
}

func TestBuiltinProfilesUseTheCurrentBase(t *testing.T) {
	names, err := BuiltinNames()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		raw, err := BuiltinContent(name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte("\nimage: "+imagename.Base+"\n")) {
			t.Errorf("%s does not use %s", name, imagename.Base)
		}
	}
}

func TestBuiltinContent(t *testing.T) {
	raw, err := BuiltinContent("codex")
	if err != nil {
		t.Fatalf("BuiltinContent(codex): %v", err)
	}
	if !bytes.Contains(raw, []byte("name: codex")) {
		t.Fatalf("BuiltinContent(codex) missing 'name: codex':\n%s", raw)
	}
	if _, err := BuiltinContent("not-a-builtin"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("BuiltinContent(not-a-builtin) err = %v, want fs.ErrNotExist", err)
	}
}
