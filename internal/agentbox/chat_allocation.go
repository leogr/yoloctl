package agentbox

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

type chatFolderPreservation struct {
	disk, box string
	moves     managedchat.ParticipantFolderMoves
}

type chatFolderPreservationKey struct{}

func WithChatFolderPreservation(ctx context.Context, disk, box string, moves managedchat.ParticipantFolderMoves) context.Context {
	return context.WithValue(ctx, chatFolderPreservationKey{}, chatFolderPreservation{disk: disk, box: box, moves: moves})
}

// ApprovedChatFolderMoves returns the caller's exact preservation decision.
// A missing decision leaves explicit enrollment to observe its current folders.
func ApprovedChatFolderMoves(ctx context.Context, disk, box string) (managedchat.ParticipantFolderMoves, bool, error) {
	selected, ok := ctx.Value(chatFolderPreservationKey{}).(chatFolderPreservation)
	if !ok {
		return managedchat.ParticipantFolderMoves{}, false, nil
	}
	if selected.disk != disk || selected.box != box {
		return managedchat.ParticipantFolderMoves{}, true, errors.New("chat folder preservation refers to a different box or disk")
	}
	return selected.moves, true, nil
}

// PreviewChatFolderPreservation is a read on the disk that owns the box.
func PreviewChatFolderPreservation(c *Config) (managedchat.ParticipantFolderMoves, error) {
	return previewChatFolderPreservation(c, true)
}

// PreviewUpgradeChatFolderPreservation observes retained folders even when the
// current Codex requirements constraint must be resolved before publication.
func PreviewUpgradeChatFolderPreservation(c *Config) (managedchat.ParticipantFolderMoves, error) {
	return previewChatFolderPreservation(c, false)
}

func previewChatFolderPreservation(c *Config, validateCodex bool) (managedchat.ParticipantFolderMoves, error) {
	var moves managedchat.ParticipantFolderMoves
	if !spaceenv.Native() {
		return moves, nil
	}
	enabled, err := DeclaresChat(c)
	if err != nil || !enabled {
		return moves, err
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return moves, err
	}
	proposed := *c
	proposed.chatLayout = ""
	proposed.chat = nil
	if validateCodex {
		if err := ValidateCodexRequirementsDeclaration(&proposed); err != nil {
			return moves, err
		}
	}
	if _, err := validatedDataMountsForFolders(&proposed); err != nil {
		return moves, err
	}
	store := nativeChatProjectionStore(c)
	box := managedchat.Box{Name: c.Name, ID: c.ID}
	owner, err := store.AllocationMember(box)
	if err != nil || owner.Server {
		return moves, err
	}
	return store.PreviewParticipantFolderMoves(box, owner.Member, owner.Member)
}

// PlanChatFolderPreservation binds the current unclaimed destinations before
// allocation. An existing approved preview remains bound to its original facts.
func PlanChatFolderPreservation(ctx context.Context, c *Config) (context.Context, error) {
	if _, approved := ctx.Value(chatFolderPreservationKey{}).(chatFolderPreservation); approved {
		return ctx, nil
	}
	moves, err := PreviewChatFolderPreservation(c)
	if err != nil || moves == (managedchat.ParticipantFolderMoves{}) {
		return ctx, err
	}
	return WithChatFolderPreservation(ctx, spaceenv.Current().DiskID, c.Name, moves), nil
}

func (a LiveApplier) PreserveApprovedChatFolders(ctx context.Context, c *Config) error {
	selected, ok := ctx.Value(chatFolderPreservationKey{}).(chatFolderPreservation)
	if !ok || selected.moves == (managedchat.ParticipantFolderMoves{}) {
		return nil
	}
	if a.VerifyStorage == nil {
		return errors.New("native data disk verification unavailable")
	}
	if err := a.VerifyStorage(ctx); err != nil {
		return err
	}
	store := nativeChatProjectionStore(c)
	if selected.disk != store.DiskID || selected.box != c.Name {
		return errors.New("chat folder preservation refers to a different box or disk")
	}
	rel, err := layout.BoxDataRelative(c.Name)
	if err != nil {
		return err
	}
	source := filepath.Join(store.Disk, rel)
	entries, err := a.Client.NativeMountInventory(ctx)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		for _, m := range entry.Mounts {
			if filepath.IsAbs(m.Source) && (pathWithin(m.Source, source) || pathWithin(source, m.Source)) {
				return fmt.Errorf("box %s still has mounted data folders", c.Name)
			}
		}
	}
	return store.PreserveParticipantFolders(c.Name, selected.moves)
}
