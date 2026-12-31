package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

const putBackFolders = "Put the missing folders back, then run the command again."

type folderQuestionKey struct{}

// askAboutFolders lets checkSharedFolders ask the person at cmd's terminal. It
// belongs before a start or a restart, while a no still leaves all as it was.
func askAboutFolders(cmd *cobra.Command) context.Context {
	return context.WithValue(cmd.Context(), folderQuestionKey{}, cmd)
}

// onlyLookAtFolders is for a space that the command has closed or stopped, and
// for every boot: a no would come too late.
func onlyLookAtFolders(ctx context.Context) context.Context {
	return context.WithValue(ctx, folderQuestionKey{}, (*cobra.Command)(nil))
}

// checkSharedFolders looks at the saved shares on this computer before a VM gets
// them. Each must be a real folder there, its own name no symlink. Missing ones
// are made, empty, only with the person's yes.
func checkSharedFolders(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if err := checkFolderSlots(boot, "start", ""); err != nil {
		return asUserError(err)
	}
	shares := slices.Clone(boot.Mounts)
	slices.SortFunc(shares, func(a, b spaceconfig.Mount) int { return strings.Compare(a.Source, b.Source) }) // outer ones first
	var missing []string
	for _, m := range shares {
		info, err := os.Lstat(m.Source)
		switch {
		case errors.Is(err, os.ErrNotExist):
			missing = append(missing, m.Source)
		case errors.Is(err, syscall.ENOTDIR), err == nil && !info.IsDir():
			return asUserError(fmt.Errorf("Space %s needs %s to be a real folder on this computer. Put the folder back in its place, then run the command again.", boot.Name, m.Source)) //nolint:staticcheck // approved sentence
		case err != nil:
			return err
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if _, err := shareMounts(boot); err != nil {
		return err
	}
	list := fmt.Sprintf("Space %s is missing these shared folders on this computer:\n  %s\n", boot.Name, strings.Join(missing, "\n  "))
	cmd, _ := ctx.Value(folderQuestionKey{}).(*cobra.Command)
	if cmd == nil || !spaceUpgradeVMInteractive(cmd) {
		return asUserError(errors.New(list + putBackFolders))
	}
	yes, err := promptYesNo(ctx, list+"Create the missing folders empty? This won't restore your files. [y/N]: ", cmd.InOrStdin(), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if !yes {
		return asUserError(errors.New(putBackFolders)) //nolint:staticcheck // approved sentence
	}
	mode := vmhost.SharedFolderMode(boot.VM.Backend)
	for _, folder := range missing {
		if err := os.MkdirAll(folder, mode); err != nil {
			if path := new(os.PathError); errors.As(err, &path) {
				err = path.Err
			}
			return asUserError(fmt.Errorf("Could not create %s: %w. %s", folder, err, putBackFolders)) //nolint:staticcheck // approved sentence
		}
		cliNotice(logging.Host, "created %s", folder)
	}
	return nil
}
