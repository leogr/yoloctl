package chatimage

import (
	"net"
	"strings"
	"testing"
)

func TestDiagramTransferSpansPrivateFrames(t *testing.T) {
	host, pane := net.Pipe()
	defer func() { _ = host.Close(); _ = pane.Close() }()
	request := DiagramFrame(1, 4, 80, 24, "", "flowchart LR\nA-->B\n"+strings.Repeat("%% note Ω\n", 12000), DiagramView{Dark: true})
	done := make(chan error, 1)
	go func() { done <- NewConn(pane, false).Send(request) }()
	got, err := NewConn(host, true).Receive()
	if err != nil || got.Op != OpDiagram || got.Request != request.Request || *got.Diagram != *request.Diagram {
		t.Fatalf("received corrupted source or metadata: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDiagramTransferRefusesMissingOrWrongSource(t *testing.T) {
	for _, broken := range []string{"missing end", "wrong digest", "wrong request"} {
		t.Run(broken, func(t *testing.T) {
			host, pane := net.Pipe()
			defer func() { _ = host.Close(); _ = pane.Close() }()
			request := DiagramFrame(1, 4, 80, 24, "", "flowchart LR\nA-->B", DiagramView{})
			go func() {
				defer func() { _ = pane.Close() }()
				conn := NewConn(pane, false)
				_ = conn.sendFrame(request)
				text, id := request.Diagram.Text, request.Request
				if broken == "wrong digest" {
					text = strings.Replace(text, "A-->B", "A-->C", 1)
				}
				if broken == "wrong request" {
					id++
				}
				chunk := []byte(text)
				_ = conn.Send(Frame{Op: OpDiagramChunk, Request: id, Chunk: &chunk})
				if broken != "missing end" {
					_ = conn.Send(Frame{Op: OpDiagramEnd, Request: id})
				}
			}()
			if _, err := NewConn(host, true).Receive(); err != ErrFraming {
				t.Fatalf("broken transfer: %v", err)
			}
		})
	}
}

func TestDiagramReplacementKeepsEvictionOrderAndCopy(t *testing.T) {
	reg := NewRegistry(NewLedger())
	reg.Activate("pane", Placement{ID: 1, Token: "diagram", SourceHash: "source", Order: 1, Rows: 2, Cols: 2}, "flowchart LR A-->B", 2)
	reg.Activate("pane", Placement{ID: 2, Token: "attachment", Order: 2, Rows: 2, Cols: 2}, "[attachment]", 2)
	next := Placement{ID: 3, Rows: 2, Cols: 2}
	if _, ok := reg.ReplaceDiagram("other", "diagram", "source", next, "flowchart LR A-->B"); ok {
		t.Fatal("another pane replaced the tile")
	}
	if _, ok := reg.ReplaceDiagram("pane", "diagram", "wrong", next, "flowchart LR A-->B"); ok {
		t.Fatal("a different source replaced the tile")
	}
	old, ok := reg.ReplaceDiagram("pane", "diagram", "source", next, "flowchart LR A-->B")
	if !ok || old.ID != 1 || reg.ledger.Chip(3) != reg.ledger.Chip(1) {
		t.Fatal("replacement lost source-based copy")
	}
	evicted, _ := reg.Activate("pane", Placement{ID: 4, Token: "next", Order: 4, Rows: 2, Cols: 2}, "[next]", 2)
	if len(evicted) != 1 || evicted[0].ID != 3 || evicted[0].Token != "diagram" || reg.Active("pane")[0].ID != 2 {
		t.Fatalf("zoom moved the older diagram: %+v", evicted)
	}
}
