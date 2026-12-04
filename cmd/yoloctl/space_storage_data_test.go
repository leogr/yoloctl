package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestSpaceStorageSelectsTheDataDiskOnly(t *testing.T) {
	oldData, oldSystem := dataStorageView, storageViewSource
	t.Cleanup(func() { dataStorageView, storageViewSource = oldData, oldSystem })
	var data, system int
	dataStorageView = func(_ context.Context, space string, out io.Writer) error {
		data++
		return encodeDataStorage(out, &dataStorageReport{Accounts: []dataStorageLeaf{}, Errors: []storageError{}})
	}
	storageViewSource = func(string) storageSource { system++; return storageFixture() }
	view := func(flags map[string][]string) error {
		req := controller.Request{ID: strings.Repeat("r", 20), Method: spaceStorageMethod, Space: "work", Flags: flags, Dash: -1}
		handled, err := runControllerView(t.Context(), req, io.Discard)
		if !handled {
			t.Fatal("space.storage not handled")
		}
		return err
	}
	if err := view(map[string][]string{"disk": {"data"}}); err != nil || data != 1 || system != 0 {
		t.Fatalf("data selection: err %v, data %d, system %d", err, data, system)
	}
	if err := view(nil); err != nil || data != 1 || system != 1 {
		t.Fatalf("unqualified request: err %v, data %d, system %d", err, data, system)
	}
	for _, flags := range []map[string][]string{
		{"disk": {"system"}}, {"disk": {"data", "data"}}, {"disk": {"Data"}}, {"disk": {"data"}, "json": {"true"}}, {"all": {"true"}},
	} {
		if err := view(flags); err == nil {
			t.Errorf("accepted %v", flags)
		}
	}
	if data != 1 || system != 1 {
		t.Fatalf("an invalid selection measured: data %d, system %d", data, system)
	}
}

func TestSpaceStorageDataIsHostOnlyRead(t *testing.T) {
	request := controller.Request{ID: strings.Repeat("r", 20), Method: spaceStorageMethod, Space: "work", Dash: -1,
		Flags: map[string][]string{spaceStorageDiskFlag: {spaceStorageDataDisk}}}
	if err := controller.Authorize(controller.Principal{}, request, "work", controllerOperations); err != nil {
		t.Fatal("host admin refused:", err)
	}
	if err := controller.Authorize(controller.Principal{Box: "lead", Incarnation: "live"}, request, "work", controllerOperations); err == nil {
		t.Fatal("an operator box may read the data disk's owners")
	}
}

func TestSpaceStorageCommandSendsTheDiskSelection(t *testing.T) {
	stubOperatorClient(t, nil)
	boot := imageUpdateFixture(t)
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	boot.Bundle = identity
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	oldLookup, oldCall := controllerSpaceLookup, callControllerView
	t.Cleanup(func() { controllerSpaceLookup, callControllerView = oldLookup, oldCall })
	controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Name: name, Status: "Running"}, true, nil
	}
	var sent []controller.Request
	main, nino := uint64(4613734400), uint64(966367641)
	decl := uint64(40960)
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		sent = append(sent, req)
		if len(req.Flags) == 0 {
			return json.NewEncoder(streams.Out).Encode(storageReport{Boxes: []storageBox{}, Errors: []storageError{}})
		}
		return encodeDataStorage(streams.Out, &dataStorageReport{
			MeasuredAt: time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC),
			Data:       &storageDisk{Total: 10 * testGiB, Free: 2 * testGiB, Used: 8 * testGiB},
			Accounts: []dataStorageLeaf{
				{Account: "main", Agent: "codex", Bytes: &main},
				{Account: "nino", Agent: "codex", Bytes: &nino},
				{Account: "slow", Agent: "claude", Reason: "not measured within its share of the one-minute budget"},
			},
			Declarations: &decl, OtherReason: "not every part was measured", Errors: []storageError{},
		})
	}
	run := func(args ...string) (string, error) {
		cmd := newSpaceStorageCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		cmd.SetContext(t.Context())
		err := cmd.Execute()
		return out.String(), err
	}
	text, err := run(boot.Name, "--disk", "data")
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || len(sent[0].Flags) != 1 || strings.Join(sent[0].Flags["disk"], ",") != "data" || sent[0].Method != spaceStorageMethod {
		t.Fatalf("sent %+v", sent)
	}
	for _, want := range []string{"@main / codex", "4.3GiB", "@nino / codex", "declarations", "@slow / claude", "unavailable  not measured within",
		"other data and filesystem reserve  unavailable  not every part was measured"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "@main / codex") > strings.Index(text, "@nino / codex") || strings.Index(text, "declarations") > strings.Index(text, "@slow / claude") {
		t.Errorf("rows not ranked by size, unmeasured last:\n%s", text)
	}
	raw, err := run(boot.Name, "--disk", "data", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var decoded dataStorageReport
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil || len(decoded.Accounts) != 3 || decoded.Accounts[2].Bytes != nil {
		t.Fatalf("json %s: %v", raw, err)
	}
	if _, err := run(boot.Name, "--disk", "system"); err != nil || len(sent) != 3 || sent[2].Flags != nil {
		t.Fatalf("the system disk request changed: %+v %v", sent, err)
	}
	if _, err := run(boot.Name); err != nil || len(sent) != 4 || sent[3].Flags != nil {
		t.Fatalf("the unqualified request changed: %+v %v", sent, err)
	}
	if _, err := run(boot.Name, "--disk", "accounts"); err == nil || len(sent) != 4 {
		t.Fatalf("an unknown disk was accepted or sent: %v", err)
	}
}
