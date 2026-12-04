package mermaid

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

const interruptedGridArgument = "__mermaid-test-interrupted-grid"

func runInterruptedGrid() int {
	frame, err := readFrame(os.Stdin, maxRequest)
	var req request
	if err != nil || strictJSON(frame, &req) != nil || !req.Natural {
		return 1
	}
	reply := response{Version: protocol, Artifact: req.Artifact, ID: req.ID, Result: Result{Status: OK}, Grid: &gridHeader{2, 1, 2}}
	if err := writeFrame(os.Stdout, reply, maxResponse); err != nil {
		return 1
	}
	if err := writeFrame(os.Stdout, gridChunk{req.ID, 0, []byte("x")}, maxResponse); err != nil {
		return 1
	}
	return 0
}

func TestNaturalViewportUsesAuthoredLayoutAndCachesGrid(t *testing.T) {
	c, starts, _ := testClient(t, selfWorker)
	method := ansi.GraphemeWidth
	source := "sequenceDiagram\n  participant A as 一個很長的名字\n  participant B as Second participant\n" +
		strings.Repeat("  A->>B: current message\n", 125) + "  B-->>A: Final label"
	ordinary := c.Render(t.Context(), source, 80, method)
	if ordinary.Status != TooTall {
		t.Fatalf("ordinary draw returned %s, expected the row limit", ordinary.Status)
	}
	got := RenderViewport(t.Context(), c, source, 24, method)
	if got.Status != OK || got.FittedTopDown || got.Columns <= 24 || len(got.Lines) <= MaxRows ||
		!strings.Contains(strings.Join(got.Lines, "\n"), "Final label") {
		t.Fatalf("natural grid: status %s, %d rows by %d columns", got.Status, len(got.Lines), got.Columns)
	}
	c.Close()
	if again, ok := c.LookupNatural(source, method); !ok || again.Columns != got.Columns || len(again.Lines) != len(got.Lines) || starts.Load() != 1 {
		t.Fatalf("completed natural layout did not survive the worker: %t %+v", ok, again)
	}
	for i := 0; i < cacheEntries; i++ {
		c.cache.put(newCacheKey(strings.Repeat("a", i+1), 0, "grapheme"), Result{Status: OK, Lines: []string{"another layout"}})
	}
	if _, ok := c.LookupNatural(source, method); ok {
		t.Fatal("evicted grid still in the cache")
	}
	if again := c.RenderNatural(t.Context(), source, method); again.Status != OK || starts.Load() != 2 {
		t.Fatalf("cache miss did not render again: %s (%d starts)", again.Status, starts.Load())
	}
}

func TestNaturalGridChunksSplitWideRowAndRejectPartialTransfer(t *testing.T) {
	method := ansi.GraphemeWidth
	text := strings.Repeat("界", gridChunkBytes/3+2) + "complete"
	result := verifyGrid(text, method)
	req := request{Version: protocol, Artifact: moduleHash(), ID: 12, Natural: true}
	var pipe bytes.Buffer
	reply := response{Version: protocol, Artifact: req.Artifact, ID: req.ID, Result: result}
	if err := writeWorkerReply(&pipe, reply, true); err != nil {
		t.Fatal(err)
	}
	data := pipe.Bytes()
	got, err := readWorkerResponse(bytes.NewReader(data), req, method)
	if err != nil || len(got.Result.Lines) != 1 || got.Result.Lines[0] != text || got.Result.Columns != result.Columns {
		t.Fatalf("complete grid: %v, %d rows, %d columns", err, len(got.Result.Lines), got.Result.Columns)
	}
	if partial, err := readWorkerResponse(bytes.NewReader(data[:len(data)-1]), req, method); !errors.Is(err, errProtocol) || len(partial.Result.Lines) != 0 {
		t.Fatalf("truncated grid was published: %s, %v", partial.Result.Status, err)
	}
}

func TestNaturalGridInterruptedWorkerRestartsWithoutCachingPartialResult(t *testing.T) {
	first := true
	c, starts, _ := testClient(t, func() *exec.Cmd {
		if first {
			first = false
			return exec.Command(os.Args[0], interruptedGridArgument)
		}
		return selfWorker()
	})
	method := ansi.GraphemeWidth
	if got := c.RenderNatural(t.Context(), simple, method); !got.Transient() {
		t.Fatalf("incomplete reply settled as %s", got.Status)
	}
	if _, found := c.LookupNatural(simple, method); found {
		t.Fatal("incomplete reply was cached")
	}
	if got := c.RenderNatural(t.Context(), simple, method); got.Status != OK || starts.Load() != 2 {
		t.Fatalf("next worker: %s with %d starts", got.Status, starts.Load())
	}
}
