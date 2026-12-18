package recipe

import (
	"context"
	"slices"
	"testing"
	"time"
)

const conversationProofRecipe = `version: 1
screens: {claude: claude}
guards:
  - if: {any_kind: person}
    stop: {outcome: needs_human}
  - if: {peer_input: "yes"}
    stop: {outcome: needs_human}
steps:
  - if: {box: {agent: claude}}
    then:
      - wait: {for: prompt_empty}
      - read: {conversation: capture}
      - type: {text: /compact, on: prompt_empty}
      - submit: {}
      - read: {conversation: compacted}
      - wait: {for: prompt_empty}
      - read: {conversation: unchanged}
    else:
      - stop: {outcome: unsupported}
`

func TestConversationProofRecipeChecks(t *testing.T) {
	r, err := ParseRecipe([]byte(conversationProofRecipe))
	if err != nil {
		t.Fatal(err)
	}
	rep := Check(r)
	claude := reportFor(rep, "claude")
	if !rep.Valid() || len(claude.Refused) != 0 || claude.Bound.Enters != 1 {
		t.Fatalf("check: %+v", rep)
	}
}

func TestCompactionProofRequiresNewEvidenceInTheSameConversation(t *testing.T) {
	old := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name        string
		changeRead  int
		newEvidence bool
		delayed     bool
		keyErr      error
		want        string
		wantEnter   bool
	}{
		{name: "new completion", newEvidence: true, want: OutcomeOK, wantEnter: true},
		{name: "idle and stale completion", want: OutcomeUnconfirmed, wantEnter: true},
		{name: "late report of an earlier completion", delayed: true, want: OutcomeUnconfirmed, wantEnter: true},
		{name: "switch before enter", changeRead: 2, want: OutcomePartial},
		{name: "switch after enter", changeRead: 3, newEvidence: true, want: OutcomeUnconfirmed, wantEnter: true},
		{name: "lost Enter reply", keyErr: ErrInputUnknown, want: OutcomeDeliveryUnknown, wantEnter: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ParseRecipe([]byte(conversationProofRecipe))
			if err != nil {
				t.Fatal(err)
			}
			terminal := newFakeAgent(t, claudeFrame(promptLine))
			terminal.keyErr = map[string]error{"enter": tt.keyErr}
			reads := 0
			run := Run{Recipe: r, Box: Box{
				Fields:   map[string]string{"agent": "claude", "adapter": "claude"},
				Terminal: terminal,
				Conversation: func(context.Context) (ConversationEvidence, error) {
					reads++
					id, at := "original", old
					if reads == tt.changeRead {
						id = "switched"
					}
					if reads >= 3 && tt.newEvidence {
						at = old.Add(time.Second)
					}
					if reads >= 3 && tt.delayed {
						at = old.Add(100 * time.Millisecond)
					}
					if reads == 3 {
						terminal.queue = append(terminal.queue, claudeFrame(promptLine))
					}
					return ConversationEvidence{ID: id, CompactedAt: at, ReadAt: old.Add(500 * time.Millisecond)}, nil
				},
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
			defer cancel()
			got := run.Execute(ctx)
			want := []string{"text /compact"}
			if tt.wantEnter {
				want = append(want, "key enter")
			}
			if got.Outcome != tt.want || !slices.Equal(terminal.events, want) {
				t.Fatalf("outcome %+v, sent %q", got, terminal.events)
			}
		})
	}
}
