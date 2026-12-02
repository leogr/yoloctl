package mermaid

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// The reported eleven-node diagram's shape and return edges, with neutral
// labels so the fixture can be used outside its original conversation.
const reviewFlowchart = `flowchart LR
A[Proposal arrives] --> B[Record brief and queue entry]
B --> C[Draft the first plan]
C --> D{Planning and source reviewers}
D -- changes --> C
D -- both accept --> E{Owner approves decisions}
E --> F[Prepare the candidate]
F --> G{Review the exact candidate tree}
G -- changes --> F
G -- both accept --> H[Run the full repository checks]
H -- fail --> F
H -- pass --> I[Run the isolated QA check if needed]
I -- fail --> F
I -- pass --> J[Fast-forward the selected branch]
J --> K[Publish and upgrade the space]
`

const resizeFlowchart = `graph LR
A[Review the report] -->|accept| B[Prepare the candidate] --> C[Review the candidate] --> D[Run the check] --> E[Post the result]
`

func TestWorkerFitsWideLeftToRightFlowcharts(t *testing.T) {
	draw := testWorkerSession(t, workerLimits{1024, renderDeadline, MaxDrawing})
	id := uint64(0)
	try := func(source string, width int, fit bool) Result {
		id++
		req := testRenderRequest(width, "grapheme", source)
		req.ID, req.FitTopDown = id, fit
		return draw(req).Result
	}
	topDown := strings.Replace(reviewFlowchart, "flowchart LR", "flowchart TD", 1)
	for _, width := range []int{50, 78, 80, 84, 118, 120} {
		first := try(reviewFlowchart, width, false)
		if first.Status != TooWide || first.NeedCols <= width {
			t.Fatalf("horizontal drawing at %d: %+v", width, first)
		}
		want := try(topDown, width, false)
		got := try(reviewFlowchart, width, true)
		if want.Status != OK || got.Status != OK || !got.FittedTopDown || got.Note() != "drawn top-down to fit" ||
			!got.valid(width, ansi.GraphemeWidth) || !slices.Equal(got.Lines, want.Lines) {
			t.Fatalf("top-down drawing at %d: got status %v, fitted %t, %d rows; direct status %v, %d rows",
				width, got.Status, got.FittedTopDown, len(got.Lines), want.Status, len(want.Lines))
		}
		for _, label := range []string{"changes", "both accept", "fail", "pass"} {
			if !strings.Contains(strings.Join(got.Lines, "\n"), label) {
				t.Fatalf("top-down drawing at %d lost label %q", width, label)
			}
		}
	}
	ordinary := try(simple, 80, true)
	if ordinary.Status != OK || ordinary.FittedTopDown || ordinary.Note() != "" ||
		!strings.Contains(strings.Join(ordinary.Lines, "\n"), "→") {
		t.Fatalf("already fitting horizontal drawing: %+v", ordinary)
	}

	var nodes []string
	for i := range 16 {
		nodes = append(nodes, fmt.Sprintf("N%d[Review candidate stage %02d]", i, i))
	}
	wrapped := "graph LR\n" + strings.Join(nodes, " --> ") + "\n"
	for _, tc := range []struct {
		source string
		want   Status
	}{
		{"graph LR\n A[" + strings.Repeat("W", 160) + "] --> B[Done]\n", TooWide},
		{wrapped, TooTall},
	} {
		original := try(tc.source, 78, false)
		top := try(strings.Replace(tc.source, "graph LR", "graph TD", 1), 78, false)
		got := try(tc.source, 78, true)
		if original.Status != TooWide || top.Status != tc.want || got.Status != TooWide ||
			got.NeedCols != original.NeedCols || got.FittedTopDown {
			t.Fatalf("fallback when TD is %s: original %+v, top-down %+v, got %+v", tc.want, original, top, got)
		}
	}
}

func TestWorkerFittingKeepsTheOldV2ReplyShape(t *testing.T) {
	exchange := testWorkerFrames(t, workerLimits{1024, renderDeadline, MaxDrawing})
	ordinary := "flowchart TD\n A --> B"
	for i, source := range []string{ordinary, resizeFlowchart, ordinary} {
		req := testRenderRequest(78, "grapheme", source)
		req.Version, req.ID = 2, uint64(i+1)
		var old struct {
			Version  int    `json:"v"`
			Artifact string `json:"artifact"`
			ID       uint64 `json:"id"`
			Result   struct {
				Status   Status   `json:"status"`
				Lines    []string `json:"lines,omitempty"`
				NeedCols int      `json:"need_cols,omitempty"`
			} `json:"result"`
		}
		if err := strictJSON(exchange(req), &old); err != nil || old.Version != 2 || old.Artifact != req.Artifact || old.ID != req.ID {
			t.Fatalf("old caller reply %d: %+v (%v)", i, old, err)
		}
		if i == 1 {
			if old.Result.Status != TooWide || old.Result.NeedCols <= req.Width || len(old.Result.Lines) != 0 {
				t.Fatalf("old caller's wide LR: %+v", old.Result)
			}
		} else if old.Result.Status != OK || len(old.Result.Lines) == 0 {
			t.Fatalf("old caller's ordinary TD: %+v", old.Result)
		}
	}
}

type fitRuntime struct {
	wazero.Runtime
	onInstantiate func(context.Context, wazero.CompiledModule, wazero.ModuleConfig) (api.Module, error)
}

func (r fitRuntime) InstantiateModule(ctx context.Context, compiled wazero.CompiledModule, config wazero.ModuleConfig) (api.Module, error) {
	return r.onInstantiate(ctx, compiled, config)
}

func TestWorkerFitSharesTheDeadlineAndStopsBeforeRetryOnCancel(t *testing.T) {
	rt := wazero.NewRuntimeWithConfig(t.Context(), wazero.NewRuntimeConfig().
		WithMemoryLimitPages(1024).WithCloseOnContextDone(true))
	defer func() { _ = rt.Close(t.Context()) }()
	if _, err := wasi_snapshot_preview1.Instantiate(t.Context(), rt); err != nil {
		t.Fatal(err)
	}
	compiled, err := rt.CompileModule(t.Context(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	req := testRenderRequest(78, "grapheme", resizeFlowchart)
	limits := workerLimits{1024, renderDeadline, MaxDrawing}
	want := render(t.Context(), rt, compiled, req, ansi.GraphemeWidth, limits)
	if want.Status != TooWide {
		t.Fatalf("horizontal drawing: %+v", want)
	}
	req.FitTopDown = true
	for _, cancelAfterFirst := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		var first context.Context
		attempts := 0
		wrapped := fitRuntime{rt, func(ctx context.Context, compiled wazero.CompiledModule, config wazero.ModuleConfig) (api.Module, error) {
			attempts++
			if first == nil {
				first = ctx
				module, err := rt.InstantiateModule(ctx, compiled, config)
				if cancelAfterFirst {
					cancel()
				}
				return module, err
			}
			if _, hasDeadline := ctx.Deadline(); !hasDeadline || ctx != first {
				t.Fatal("fitted drawing must use the first attempt's deadline")
			}
			// A failed retry must return the original width reason.
			return nil, errors.New("injected fitting failure")
		}}
		got := render(ctx, wrapped, compiled, req, ansi.GraphemeWidth, limits)
		cancel()
		if got.Status != TooWide || got.NeedCols != want.NeedCols || got.FittedTopDown ||
			(cancelAfterFirst && attempts != 1) || (!cancelAfterFirst && attempts != 2) {
			t.Fatalf("cancel after first: %t, %d attempts, got %+v, want %+v", cancelAfterFirst, attempts, got, want)
		}
	}
}
