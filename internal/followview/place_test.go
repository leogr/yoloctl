package followview

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
)

// Follow, chat links and an operator's Tab read at the share's place and show
// the names of the computer. The VM has other things at those names.
func TestGuestReadsAtTheSharesPlace(t *testing.T) {
	computer, vm := fixtureDir(t), fixtureDir(t)
	place := vmapi.SharePlace
	t.Cleanup(func() { vmapi.SharePlace = place })
	vmapi.SharePlace = func(share string) string { return vm + strings.TrimPrefix(share, computer) }
	code, lib := filepath.Join(computer, "code"), filepath.Join(computer, "code", "lib")
	for root, content := range map[string]string{computer: "the VM's own", vm: "shared"} {
		if err := os.MkdirAll(filepath.Join(root, "code", "lib"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(root, "code", "lib", "doc.md"), []byte(content))
		writeFixture(t, filepath.Join(root, "code", "lib", content), nil)
	}
	writeFixture(t, filepath.Join(computer, "code", "only-in-the-vm.md"), nil)
	file := filepath.Join(lib, "doc.md")
	// Alone, and with a share added around it.
	for _, roots := range [][]string{{lib}, {lib, code}} {
		if reply := guestCall(t, guestRequest{Op: "read", Path: file, Roots: roots}); reply["error"] != nil || fmt.Sprint(reply["size"]) != fmt.Sprint(len("shared")) {
			t.Errorf("%v: read %v", roots, reply)
		}
		image := guestCall(t, guestRequest{Op: "read-image", Path: file, Roots: roots})
		if image["image"] != base64.StdEncoding.EncodeToString([]byte("shared")) {
			t.Errorf("%v: picture %v", roots, image)
		}
		probes := guestCall(t, guestRequest{Op: "probe", Paths: []string{file}, Roots: roots})["probes"]
		if !reflect.DeepEqual(probes, map[string]any{file: ""}) {
			t.Errorf("%v: probed %v", roots, probes)
		}
		if entries := fmt.Sprint(guestCall(t, guestRequest{Op: "list", Path: lib, Roots: roots})["entries"]); entries != "[doc.md shared]" {
			t.Errorf("%v: listed %s", roots, entries)
		}
		entries, err := ReadSharedDir(roots, lib)
		if err != nil || len(entries) != 2 {
			t.Errorf("%v: listed %v, %v", roots, entries, err)
		}
	}
	// A share that isn't in the VM needs a restart. A file that is gone doesn't.
	other := filepath.Join(computer, "other")
	for _, op := range []guestRequest{{Op: "read", Path: filepath.Join(other, "doc.md")}, {Op: "list", Path: other}} {
		op.Space, op.Roots = "work", []string{code, other}
		kind := map[string]string{"read": "file", "list": "folder"}[op.Op]
		want := fmt.Sprintf("%s (%s) is shared with space work, but the shared folder %s isn't in the VM. Check that %[3]s is a real folder on this computer, then restart the space: yoloctl space stop work && yoloctl space start work", kind, op.Path, other)
		if reply := guestCall(t, op); reply["error"] != want {
			t.Errorf("%s of a share that isn't in the VM: %v", op.Op, reply)
		}
	}
	own := filepath.Join(code, "only-in-the-vm.md")
	reply := guestCall(t, guestRequest{Op: "read", Path: own, Roots: []string{code}})
	if message := fmt.Sprint(reply["error"]); !strings.Contains(message, "no such file") || strings.Contains(message, "restart") || strings.Contains(message, vm) {
		t.Errorf("the VM's own file: %v", reply)
	}
}
