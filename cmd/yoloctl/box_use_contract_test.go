package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/spf13/cobra"
)

const (
	boxUseContractDir = "../../docs/api/box-use/v1"
	boxUseCheckerDir  = "../../scripts/box-use-schema"
)

type boxUseSchemaChecker struct {
	executable string
}

func buildBoxUseSchemaChecker(t *testing.T) boxUseSchemaChecker {
	t.Helper()
	// Go's test cache tracks the parent process's file accesses. Register
	// inputs read by the compiler or checker subprocess so a schema or
	// validator-only edit invalidates a cached CLI test.
	for _, path := range []string{
		filepath.Join(boxUseContractDir, "request.schema.json"),
		filepath.Join(boxUseContractDir, "response.schema.json"),
		filepath.Join(boxUseCheckerDir, "main.go"),
		filepath.Join(boxUseCheckerDir, "go.mod"),
		filepath.Join(boxUseCheckerDir, "go.sum"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	// One build serves every test of this binary: a separate module's
	// `go build` per test was most of these tests' time, and under load it
	// took the package past go test's limit.
	boxUseCheckerBuild.once.Do(func() {
		// Only the process that builds makes the directory: the binary's
		// re-executed children that exit inside a test never reach
		// TestMain's removal.
		dir, err := os.MkdirTemp("", "box-use-schema-")
		if err != nil {
			boxUseCheckerBuild.err = err
			return
		}
		boxUseCheckerBuild.dir = dir
		binary := filepath.Join(dir, "box-use-schema")
		cmd := exec.CommandContext(t.Context(), "go", "-C", boxUseCheckerDir, "build", "-mod=readonly", "-o", binary, ".")
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
		if out, err := cmd.CombinedOutput(); err != nil {
			boxUseCheckerBuild.err = fmt.Errorf("build schema checker: %v\n%s", err, out)
			return
		}
		boxUseCheckerBuild.binary = binary
	})
	if boxUseCheckerBuild.err != nil {
		t.Fatal(boxUseCheckerBuild.err)
	}
	return boxUseSchemaChecker{executable: boxUseCheckerBuild.binary}
}

// boxUseCheckerBuild is the schema checker built once per test binary; TestMain
// removes its directory after the tests.
var boxUseCheckerBuild struct {
	once   sync.Once
	dir    string
	binary string
	err    error
}

type boxUseSchema struct {
	executable string
	name       string
	strict     bool
}

func (c boxUseSchemaChecker) schema(name string, strict bool) boxUseSchema {
	return boxUseSchema{executable: c.executable, name: name, strict: strict}
}

func (s boxUseSchema) validate(ctx context.Context, line string) error {
	args := []string{filepath.Join(boxUseContractDir, s.name+".schema.json")}
	if s.strict {
		args = append([]string{"-strict"}, args...)
	}
	cmd := exec.CommandContext(ctx, s.executable, args...)
	cmd.Stdin = strings.NewReader(line)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func boxUseRecord(t *testing.T, schema boxUseSchema, line string) map[string]any {
	t.Helper()
	if err := schema.validate(t.Context(), line); err != nil {
		t.Fatalf("record %q violates %s: %v", line, schema.name, err)
	}
	decoder := json.NewDecoder(strings.NewReader(line))
	decoder.UseNumber()
	var record map[string]any
	if err := decoder.Decode(&record); err != nil {
		t.Fatalf("invalid JSONL record %q: %v", line, err)
	}
	return record
}

func boxUseRecords(t *testing.T, schema boxUseSchema, stream string) []map[string]any {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(stream))
	scanner.Buffer(make([]byte, 4096), 512<<10)
	var records []map[string]any
	for scanner.Scan() {
		records = append(records, boxUseRecord(t, schema, scanner.Text()))
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

func stubBoxUseContractTarget(t *testing.T, target controllerTarget) {
	t.Helper()
	stubOperatorClient(t, nil)
	old := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = old })
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return target, nil
	}
}

func TestBoxUseV1SchemaExamples(t *testing.T) {
	schemas := buildBoxUseSchemaChecker(t)
	request := schemas.schema("request", false)
	response := schemas.schema("response", false)
	strict := schemas.schema("response", true)
	for _, mode := range []string{"finite", "persistent"} {
		t.Run(mode, func(t *testing.T) {
			for name, schema := range map[string]boxUseSchema{
				"requests": request, "stdout": strict,
			} {
				data, err := os.ReadFile(filepath.Join(boxUseContractDir, mode+"-"+name+".jsonl"))
				if err != nil {
					t.Fatal(err)
				}
				if records := boxUseRecords(t, schema, string(data)); len(records) == 0 {
					t.Fatalf("empty %s example", name)
				}
			}
		})
	}
	boxUseRecord(t, request, `{"id":"max","op":"screen","since":18446744073709551615}`)
	const readyWithExtra = `{"type":"ready","version":1,"session":"s","client":"c","new_field":42}`
	boxUseRecord(t, response, readyWithExtra)
	const screenWithExtra = `{"id":"s","type":"screen","screen":{"revision":1,"rows":1,"cols":1,"start_row":0,"cursor":{"row":0,"col":0,"visible":true},"alternate":false,"holding":false,"input":{"sequence":0,"peer_revision":0,"new_field":42},"truncated":false,"full":true,"lines":[""]}}`
	boxUseRecord(t, response, screenWithExtra)
	for _, tc := range []struct {
		schema boxUseSchema
		line   string
	}{
		{request, `{"id":"overflow","op":"screen","since":18446744073709551616}`},
		{request, `{"id":"unexpected","op":"detach","since":0}`},
		{request, `{"id":"missing","op":"text"}`},
		{request, `{"id":"null","op":"wait","since":null}`},
		{response, `{"type":"ready","version":1,"session":"s"}`},
		{response, `{"type":"sent_v2","id":"s"}`},
		{strict, readyWithExtra},
		{strict, screenWithExtra},
		{strict, `{"type":"sent","id":"s","timed_out":true}`},
	} {
		if err := tc.schema.validate(t.Context(), tc.line); err == nil {
			t.Errorf("validator accepted %s", tc.line)
		}
	}
}

func TestBoxUseV1BatchHandshakeCompatibility(t *testing.T) {
	batch, err := boxuse.ReadBatch(strings.NewReader(`{"id":"d","op":"detach"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, ready string
		wantAction  bool
	}{
		{"unknown optional field", `{"type":"ready","version":1,"session":"s","client":"c","new_field":42}`, true},
		{"incompatible version", `{"type":"ready","version":2,"session":"s","client":"c"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			var action string
			err := batch.Run(t.Context(), &out, func(_ context.Context, in io.Reader, stdout io.Writer) error {
				if _, err := io.WriteString(stdout, tc.ready+"\n"); err != nil {
					return err
				}
				scanner := bufio.NewScanner(in)
				if scanner.Scan() {
					action = scanner.Text()
					_, err := io.WriteString(stdout, "{\"type\":\"detached\",\"id\":\"d\"}\n")
					return err
				}
				return scanner.Err()
			})
			if tc.wantAction {
				if err != nil || action != `{"id":"d","op":"detach"}` {
					t.Fatalf("compatible record did not dispatch detach: action=%q, err=%v", action, err)
				}
			} else if err == nil || action != "" || out.String() != tc.ready+"\n" {
				t.Fatalf("incompatible handshake: action=%q, stdout=%q, err=%v", action, out.String(), err)
			}
		})
	}
}

func TestBoxUseV1TruncatedScreens(t *testing.T) {
	schemas := buildBoxUseSchemaChecker(t)
	response := schemas.schema("response", true)
	const byteCut = 163
	prefix := strings.Repeat("y", 166)
	for _, tc := range []struct {
		name                            string
		rows, cols, startRow, lineCount int
		text, lastLine                  string
	}{
		{"row crop", 201, 20, 1, 200, "above\r\ninside", ""},
		{"UTF-8 byte trim", 180, 200, 0, byteCut + 1, strings.Repeat(strings.Repeat("x", 199)+"\r\n", byteCut) + prefix + "✓", prefix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view, err := terminal.New(tc.rows, tc.cols, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = view.Close() }()
			if _, err := io.WriteString(view, tc.text); err != nil {
				t.Fatal(err)
			}
			snapshot, err := view.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			target := controllerTarget{Operator: true, Call: func(ctx context.Context, _ controller.Request, streams controller.ClientIO) error {
				if err := boxUseBootstrap(streams.View, snapshot); err != nil {
					return err
				}
				select {
				case <-streams.Signals:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}}
			stubBoxUseContractTarget(t, target)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			root := newClientRootCmd()
			root.SetArgs([]string{"box", "attach", "coder", "--box-use"})
			root.SetIn(strings.NewReader(`{"id":"screen","op":"screen"}`))
			var stdout strings.Builder
			root.SetOut(&stdout)
			root.SetErr(io.Discard)
			if err := root.ExecuteContext(ctx); err != nil {
				t.Fatal(err)
			}
			records := boxUseRecords(t, response, stdout.String())
			if len(records) != 3 || records[0]["type"] != "ready" || records[1]["type"] != "screen" ||
				records[2]["type"] != "detached" || records[2]["id"] != nil {
				t.Fatalf("unexpected truncated screen stream: %s", stdout.String())
			}
			screen := records[1]["screen"].(map[string]any)
			lines := screen["lines"].([]any)
			start, err := screen["start_row"].(json.Number).Int64()
			if err != nil || start != int64(tc.startRow) || screen["full"] != true || screen["truncated"] != true ||
				len(lines) != tc.lineCount || lines[len(lines)-1] != tc.lastLine {
				t.Fatalf("truncation: start_row=%v, full=%v, truncated=%v, lines=%d, final=%q", screen["start_row"],
					screen["full"], screen["truncated"], len(lines), lines[len(lines)-1])
			}
			if tc.startRow > 0 && lines[0] != "inside" {
				t.Fatalf("first retained line=%q, want inside", lines[0])
			}
		})
	}
}
