package mermaid

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// A sequence diagram whose statements are separated by ";" draws exactly as
// the same statements on their own lines (PLAN #13 item 3), at every corpus
// width in both width methods. Sent to the renderer unsplit, each of them
// draws something else or fails, so the split is what makes them right.
func TestSequenceStatementsDrawAsSeparateLines(t *testing.T) {
	draw := drawAdmitted(t)
	ctx := t.Context()
	rt, compiled := testRuntime(t)
	raw := func(source string) string { return drawRaw(t, rt, compiled, source) }
	for _, tc := range []struct{ joined, lines string }{
		{"sequenceDiagram\nA->>B: build;B-->>A: ready", "sequenceDiagram\nA->>B: build\nB-->>A: ready"},
		{"sequenceDiagram\nA->>B: m\nNote over A: a;B->>A: yes", "sequenceDiagram\nA->>B: m\nNote over A: a\nB->>A: yes"},
		{"sequenceDiagram;participant A;participant B;A->>B: hi;", "sequenceDiagram\nparticipant A\nparticipant B\nA->>B: hi"},
		{"sequenceDiagram\n  alt ok;B->>A: yes;else no;B->>A: later;end;\n", "sequenceDiagram\n  alt ok\n  B->>A: yes\n  else no\n  B->>A: later\n  end\n"},
		{"sequenceDiagram\nA->>B: hi; %% B->>A: not drawn", "sequenceDiagram\nA->>B: hi"},
		{"sequenceDiagram\nA->>B: build; %% example #59;", "sequenceDiagram\nA->>B: build\n%% example #59;"},
		{"sequenceDiagram\nA->>B: x;B->>A: file #2, C#; y", "sequenceDiagram\nA->>B: x\nB->>A: file #2, C#; y"},
	} {
		for _, width := range fidelityWidths {
			if joined, lines := draw(tc.joined, width), draw(tc.lines, width); joined != lines {
				t.Errorf("%q at %d:\n%s\nwant as %q:\n%s", tc.joined, width, joined, tc.lines, lines)
			}
		}
		if raw(tc.joined) == raw(tc.lines) {
			t.Errorf("%q draws the same unsplit: the case proves nothing", tc.joined)
		}
	}
	// The width method does not change what is split.
	joined := "sequenceDiagram\nA->>B: café;B-->>A: 好"
	lines := "sequenceDiagram\nA->>B: café\nB-->>A: 好"
	for _, width := range fidelityWidths {
		a := render(ctx, rt, compiled, testRenderRequest(width, "wcwidth", joined), ansi.WcWidth, workerLimits{1024, 2 * time.Second, MaxDrawing})
		b := render(ctx, rt, compiled, testRenderRequest(width, "wcwidth", lines), ansi.WcWidth, workerLimits{1024, 2 * time.Second, MaxDrawing})
		if a.Status != OK || golden(a) != golden(b) {
			t.Errorf("wcwidth at %d: %s\n%s\nwant\n%s", width, a.Status, golden(a), golden(b))
		}
	}
}

// drawRaw runs the artifact at 80 columns on source as typed, without the
// worker's rewrite: what the renderer did with these sources before.
func drawRaw(t *testing.T, rt wazero.Runtime, compiled wazero.CompiledModule, source string) string {
	t.Helper()
	ctx := t.Context()
	var out strings.Builder
	module, err := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().
		WithName("").WithArgs("mermaid", "80").WithStdin(strings.NewReader(source)).WithStdout(&out))
	if module != nil {
		_ = module.Close(ctx)
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return out.String()
}

func testRuntime(t *testing.T) (wazero.Runtime, wazero.CompiledModule) {
	t.Helper()
	skipUnderRace(t)
	ctx := t.Context()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(1024).WithCloseOnContextDone(true))
	t.Cleanup(func() { _ = rt.Close(ctx) })
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		t.Fatal(err)
	}
	compiled, err := rt.CompileModule(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	return rt, compiled
}
