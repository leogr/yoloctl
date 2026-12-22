package main

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

// Finding 5. The box's report files hold only the newest reports. A long
// session drops the one that named its conversation. The next start must
// still resume that conversation. The files are modelled on the reporter's
// own rule (helpers/agent-observe/src/writer.rs, append: a new file at
// 256 KiB, two are kept); its lines go through the reader's own check.
func TestBughuntSessions5LongSessionKeepsTheReportedConversation(t *testing.T) {
	const first, reported = "0f8fad5b-d9cb-469f-a165-70867728950e", "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	const start = `{"v":1,"event":"SessionStart","pid":%d,"ts":"2026-12-21T21:32:26.894667638Z","session_id":"%s","source":"%s","dur_ms":0.139}` + "\n"
	for _, agent := range []struct {
		name, later string // later is what the agent keeps writing
		starts      []string
		cfg         *agentbox.Config
		want        []string
	}{
		{
			"claude, after /clear",
			`{"v":1,"event":"statusline","pid":%d,"ts":"2026-12-21T21:40:00.894667638Z","session_id":"` + reported + `","model":"claude-opus-5-6","effort":"xhigh","version":"2.1.312","ctx_size":1000000,"ctx_pct":31,"ctx_used":310000,"wrapped":false,"cost_usd":12.345678,"cost_est":true,"lines_added":1234,"lines_removed":321,"dur_ms":0.198}` + "\n",
			[]string{fmt.Sprintf(start, 10, first, "startup"), fmt.Sprintf(start, 11, reported, "clear")},
			claudeBox(), []string{"--resume", reported},
		},
	} {
		for _, reports := range []int{100, 5000} {
			t.Run(fmt.Sprintf("%s/%d reports", agent.name, reports), func(t *testing.T) {
				f := newObserveFixture(t)
				if _, err := f.planObserved(agent.cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				files := map[uint64][]byte{}
				var k uint64
				write := func(line string) {
					if _, ok := observe.ParseLine([]byte(line)); !ok {
						t.Fatalf("the reader refuses the test's own line: %s", line)
					}
					if len(files[k])+len(line) > observe.FileBytes {
						k++
						if k >= 2 {
							delete(files, k-2)
						}
					}
					files[k] = append(files[k], line...)
				}
				for _, line := range agent.starts {
					write(line)
				}
				for i := range reports {
					write(fmt.Sprintf(agent.later, 100+i))
				}
				readObservationFn = func(_ context.Context, _ string, gen uint64, cur observe.Cursor, _ int, at time.Time) (observe.Result, error) {
					res := observe.Result{Cursor: observe.Cursor{Generation: gen, K: k}, Health: observe.HealthOK}
					for n := cur.K; gen == 1 && n <= k; n++ {
						offset := int64(0)
						for line := range slices.Values(splitLines(files[n])) {
							o, _ := observe.ParseLine(line)
							offset += int64(len(line))
							o.Generation, o.K, o.Offset, o.ReadAt = gen, n, offset, at
							res.Observations = append(res.Observations, o)
							res.Cursor.Offset = offset
						}
					}
					return res, nil
				}

				f.exit("coder", 0)
				f.noteExit(agent.cfg)
				if _, err := f.planObserved(agent.cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				argv := f.starts[1]
				if i := slices.Index(argv, agent.want[0]); i < 0 || argv[i+1] != agent.want[1] {
					t.Fatalf("the next start does not resume the conversation in use, %s: %v", reported, argv)
				}
			})
		}
	}
}

func splitLines(data []byte) (lines [][]byte) {
	for len(data) > 0 {
		n := slices.Index(data, '\n') + 1
		lines = append(lines, data[:n])
		data = data[n:]
	}
	return lines
}
