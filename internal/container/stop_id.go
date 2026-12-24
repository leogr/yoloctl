package container

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// stopKillWait is how long a stop waits for the container's end after its
// SIGKILL. nerdctl waits without a limit, and a process that waits in the
// kernel for an answer that never comes ends only with the VM.
const stopKillWait = 2 * time.Minute

// StopUnfinished is a stop whose container has not ended, not even after its
// SIGKILL. It may still end later.
type StopUnfinished struct{ cause error }

func (e *StopUnfinished) Error() string {
	return "the container has not ended two minutes after kill -9; stopping the space ends it"
}
func (e *StopUnfinished) Unwrap() error { return e.cause }

// stopEngine is every stop's one engine call, by full ID.
func (c *Client) stopEngine(ctx context.Context, id string, grace time.Duration) error {
	markEngineStop(ctx)
	recordStopped(ctx, id)
	limit, cancel := c.withTimeout(ctx, grace+stopKillWait)
	defer cancel()
	err := c.nerdctlEcho(limit, "stop", "--time", strconv.Itoa(int(grace.Seconds())), id)
	if err != nil && ctx.Err() == nil && limit.Err() != nil {
		return &StopUnfinished{cause: err}
	}
	return err
}

// StopContainerID requests one actual stop of an independently owned full CID.
// Immediate preserves forced destruction's SIGKILL/no-grace behavior using
// nerdctl's explicit zero timeout. Both paths retain the real command reply;
// inactivity, namespace retirement, remaining consumers and nonforced removal
// still need their independent proofs. No name lookup, retry or gone fallback.
func (c *Client) StopContainerID(ctx context.Context, id string, immediate bool) error {
	if len(id) != 64 {
		return errors.New("container stop requires a complete owned ID")
	}
	for _, r := range id {
		if r < '0' || r > '9' && r < 'a' || r > 'f' {
			return errors.New("container stop requires a canonical owned ID")
		}
	}
	grace := stopGrace
	if immediate {
		grace = 0
	}
	return c.stopEngine(ctx, id, grace)
}
