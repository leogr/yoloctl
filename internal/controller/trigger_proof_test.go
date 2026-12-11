package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTriggerReceiptVisibilityFollowsAdmission(t *testing.T) {
	h := hello()
	const disk = "11111111111111111111111111111111"
	server := &Server{
		Hello: h, DiskID: disk, Receipts: Receipts{Dir: t.TempDir()},
		Operations:     map[string]Operation{"box.action": {BoxAllowed: true, Mutates: true}},
		CheckPrincipal: func(_ context.Context, _ Principal) error { return nil },
		Execute:        func(context.Context, Principal, Request, Streams) (int, error) { return 0, nil },
	}
	proof := TriggerProof{Invocation: "first", Source: "source", Space: h.Space, DiskID: disk, Generation: h.Generation}
	other := proof
	other.Invocation = "second"
	call := func(proof TriggerProof, req Request) (string, error) {
		t.Helper()
		client, peer := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			server.ServeTriggerConn(t.Context(), peer, proof)
		}()
		var out bytes.Buffer
		err := Call(t.Context(), client, h, req, ClientIO{Out: &out})
		<-done
		return out.String(), err
	}
	child := request("box.action")
	if _, err := call(proof, child); err != nil {
		t.Fatal(err)
	}
	query := request("control.status")
	query.Payload, _ = json.Marshal(map[string]string{"id": child.ID})
	read := func(proof TriggerProof) operationView {
		t.Helper()
		raw, err := call(proof, query)
		if err != nil {
			t.Fatal(err)
		}
		var result operationView
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, "trigger:") {
			t.Fatalf("internal invocation identity was published: %s", raw)
		}
		return result
	}
	if view := read(proof); view.State != "complete" || view.Historical != nil {
		t.Fatalf("first receipt: %+v", view)
	}
	if _, err := call(other, query); err == nil {
		t.Fatal("second invocation read the first receipt")
	}
	if _, err := call(other, request("control.receipts.watch")); err == nil {
		t.Fatal("private invocation received the general receipt watch")
	}
	if _, err := call(other, child); err == nil {
		t.Fatal("receipt ID could be replayed")
	}
	// Admit the later execution while earlier durable history is unreadable.
	// Make the first receipt readable again before late publication.
	stored, err := server.Receipts.Read(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(server.Receipts.Dir, child.ID+".json")
	if err := os.WriteFile(path, []byte("unreadable earlier record"), 0600); err != nil {
		t.Fatal(err)
	}
	server.Execute = func(context.Context, Principal, Request, Streams) (int, error) {
		return 0, server.Receipts.Save(stored)
	}
	if _, err := call(other, child); err != nil {
		t.Fatal(err)
	}
	if view := read(other); view.Historical != nil {
		t.Fatalf("earlier admission was exposed: %+v", view)
	}
	if view := read(proof); view.Source != "history-only" || view.Historical == nil {
		t.Fatalf("first invocation lost visibility of its own record after ID reuse: %+v", view)
	}
	unknown := proof
	unknown.Generation = h.Generation + "-other"
	if _, err := call(unknown, query); err == nil {
		t.Fatal("another controller generation was accepted")
	}
}
