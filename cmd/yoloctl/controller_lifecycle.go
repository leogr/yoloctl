package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
)

// newClientRootCmd shares every public command definition with workers, then
// routes space-owned execution to the controller. Host lifecycle retains only
// its local boot record and selected VM adapter authority.
func newClientRootCmd() *cobra.Command {
	root := newBaseRootCmd()
	root.Annotations = map[string]string{"controller-client": "true"}
	routeControllerCommands(root)
	space, _, _ := root.Find([]string{"space"})
	for _, action := range []string{"create", "start", "stop", "recreate", "destroy"} {
		cmd, _, _ := root.Find([]string{"space", action})
		cmd.RunE = hostControllerLifecycle(action)
		if action == "start" {
			cmd.Flags().Bool("update-controller", false, "Explicitly select this yoloctl build for the space controller and helpers")
			cmd.Flags().Bool("restart-sessions", false, "With --update-controller, restart without asking the boxes whose agent sessions still run the previous build; each restart tries to start a session using the box's agent session default")
		}
		if action == "recreate" {
			cmd.Flags().Bool("update-vm-image", false, "Prepare/select this build's Firecracker image and controller, or resume a pending image update")
			cmd.Flags().String("vm-image", "", "Replace the Firecracker VM using this verified image directory and the current controller build")
			cmd.Flags().Bool("rollback-vm-image", false, "Recover a pending update using its previous image, if compatible with this build; native data is not rolled back")
			if vmapi.KnownBackend("libkrun") && slices.Contains(vmhost.BackendNames(), "libkrun") {
				cmd.Flags().Lookup("vm-image").Usage = "Replace the Firecracker or libkrun VM using this verified image directory and the current controller build"
			}
			cmd.MarkFlagsMutuallyExclusive("update-vm-image", "vm-image", "rollback-vm-image")
		}
	}
	space.AddCommand(newSpaceExportCmd(), newSpaceImportCmd(), newSpaceOperationCmd(), newSpaceViewCmd(), newSpaceStorageCmd(), newSpaceSetCmd(), newSpaceEditCmd())
	space.AddCommand(newSpaceUpgradeCmd())
	root.AddCommand(newChatCmd(), newFollowCmd(), newActivityCmd())
	if auditHostAvailable() {
		root.AddCommand(newAuditCmd())
	}
	show, _, _ := root.Find([]string{"space", "show"})
	show.RunE = controllerSpaceShow
	list, _, _ := root.Find([]string{"space", "list"})
	list.RunE = controllerSpaceList
	mountList, _, _ := root.Find([]string{"space", "mount", "list"})
	mountList.RunE = controllerMountList
	for _, action := range []string{"add", "remove"} {
		cmd, _, _ := root.Find([]string{"space", "mount", action})
		cmd.RunE = controllerMountChange(action)
		wrapHostLogCommand(cmd, logging.Host)
	}
	shell, _, _ := root.Find([]string{"space", "ssh"})
	shell.RunE = controllerSpaceShell
	registerCompletions(root)
	guardOperatorCommands(root)
	return root
}

// validateInstancePaths is the space backend's read-only boot preflight. A
// backend this build lacks is refused here, as on darwin for Firecracker.
// Tests that model a space of such a backend replace it.
var validateInstancePaths = vmhost.ValidateInstancePaths

func hostControllerLifecycle(action string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if operator, err := loadOperatorClient(); err != nil {
			return err
		} else if operator != nil {
			return asUserError(errors.New("box operator cannot administer spaces"))
		}
		space, err := resolveSpacePositional(args)
		if err != nil {
			return err
		}
		if action == "create" {
			if err := layout.ValidateName("space", space); err != nil {
				return asUserError(err)
			}
			// Before the space's lock: a file of root's in the person's
			// folder would stop the run that the refusal advises.
			if hostUID() == 0 {
				return asUserError(rootSpaceRefusal("create", runtime.GOOS))
			}
		}
		titles := map[string]string{"create": "Creating", "start": "Starting", "upgrade": "Upgrading", "stop": "Stopping", "recreate": "Recreating", "destroy": "Destroying"}
		results := map[string]string{"create": "Created space " + space, "start": "Space " + space + " ready", "upgrade": "Upgraded space " + space, "stop": "Stopped space " + space, "recreate": fmt.Sprintf("recreated space %s", space), "destroy": "Destroyed space " + space}
		title := titles[action] + " space " + space
		if action == "create" {
			if backend, _ := cmd.Flags().GetString("backend"); vmapi.IsLibkrun(backend) && vmapi.KnownBackend(backend) {
				title += " (libkrun trial)"
				results[action] += " (libkrun trial)."
			}
		}
		upgrade := action == "upgrade"
		if upgrade {
			ctx := cmd.Context()
			reader := &retainedChatReader{}
			upgradeCtx := vmhost.WithUpgradeDiagnostics(context.WithValue(ctx, spaceUpgradeKey{}, true), space)
			cmd.SetContext(context.WithValue(upgradeCtx, retainedChatInventoryKey{}, reader))
			defer cmd.SetContext(ctx)
			defer reader.closeRetained(ctx)
		}
		return cliOperation(cmd, title, results[action], space, func() error {
			update, restartSessions := upgrade, false
			var vmResult spaceUpgradeVMResult
			if action == "start" {
				update, _ = cmd.Flags().GetBool("update-controller")
				restartSessions, _ = cmd.Flags().GetBool("restart-sessions")
				if restartSessions && !update {
					return asUserError(errors.New("--restart-sessions requires --update-controller"))
				}
			}
			if action == "start" || upgrade {
				if upgrade {
					if err := checkUpgradeCatalogs(space); err != nil {
						return err
					}
				}
				// Compatibility may offer recreation before taking the lifecycle
				// lock. Refuse an unbootable target before that offer as well.
				boot, err := loadRequiredSpaceBootstrap(space)
				if err != nil {
					return err
				}
				if err := validateInstancePaths(boot.VM.Backend, space); err != nil {
					return asUserError(err)
				}
				if err := checkFolderSlots(boot, action, ""); err != nil {
					return asUserError(err)
				}
				repaired := false
				if update && boot.ImageUpdate == nil {
					repaired, err = renewVMAtOldPlaces(cmd, boot)
				}
				if err == nil && !repaired {
					repaired, err = prepareCommandVMCompatibility(cmd, space)
				}
				if err != nil {
					return err
				}
				if upgrade && repaired {
					return finishRepairedSpaceUpgrade(cmd, space)
				}
				if upgrade {
					// A VM that this build proves does not match it is offered for
					// recreation before the controller update; the recreate deploys
					// this build, so the box review continues on the new VM.
					recreated, result, err := offerSpaceUpgradeVMRecreate(cmd, space)
					if err != nil {
						return err
					}
					if !recreated {
						// Decision A: without this build's chat server the
						// controller update does not run.
						recreated, err = checkSpaceUpgradeChatRoom(cmd, space, result)
						if err != nil {
							return err
						}
					}
					if recreated {
						return finishRepairedSpaceUpgrade(cmd, space)
					}
					vmResult = result
				}
			}
			release, err := lockHostLifecycle(cmd, space)
			if err != nil {
				return err
			}
			defer release()
			if action == "create" {
				return createControllerSpace(cmd, space)
			}
			boot, err := loadRequiredSpaceBootstrap(space)
			if err != nil {
				return err
			}
			// Recheck the locked snapshot before either boot or recreate teardown.
			// Cleanup remains available.
			if action == "start" || upgrade || action == "recreate" {
				if err := validateInstancePaths(boot.VM.Backend, space); err != nil {
					return asUserError(err)
				}
				if err := checkFolderSlots(boot, action, ""); err != nil {
					return asUserError(err)
				}
			}
			// Only recreate allocates VM storage; start leaves other spaces'
			// bundles uninspected.
			if action == "recreate" {
				if err := vmhost.ValidateInstancePlacement(boot.VM.Backend, space); err != nil {
					return asUserError(err)
				}
			}
			switch action {
			case "start", "upgrade":
				seed, err := loadControllerSeed(space)
				if err != nil {
					return err
				}
				if reader, ok := cmd.Context().Value(retainedChatInventoryKey{}).(*retainedChatReader); ok && update {
					if err := reader.recheckRoom(cmd.Context(), boot, cmd.ErrOrStderr()); err != nil {
						return err
					}
					reader.closeOn(boot)
				}
				if err := startControllerSpace(askAboutFolders(cmd), boot, update, seed, cmd.ErrOrStderr()); err != nil {
					var mismatch *spaceVMCompatibilityError
					if !errors.As(err, &mismatch) {
						return err
					}
					var retained *bootedRetainedVMError
					if upgrade && vmRepairInteractive(cmd) && errors.As(err, &retained) {
						if deployErr := deployRetainedUpgradeController(cmd.Context(), boot, cmd.ErrOrStderr()); deployErr != nil {
							return deployErr
						}
					}
					release() // approved recreation owns its own lifecycle lock
					if err := offerSpaceVMRecreate(cmd, boot, err); err != nil || !upgrade {
						return err
					}
					return finishRepairedSpaceUpgrade(cmd, space)
				}
				if upgrade {
					if err := bindUpgradeSelection(cmd.Context(), boot); err != nil {
						return err
					}
				}
				if err := retireControllerSeed(space); err != nil || !update {
					if err == nil {
						warnHostDisk(cmd.Context(), boot)
					}
					return err
				}
				// The prompt and the box restarts run outside the host lifecycle
				// lock; each restart takes the controller's own native locks.
				release()
				if upgrade {
					return finishSpaceUpgrade(cmd, boot, vmResult)
				}
				err = offerSessionRestarts(cmd.Context(), space, hostSessionRestartOffer(cmd, boot), restartSessions)
				if err == nil {
					warnHostDisk(cmd.Context(), boot)
				}
				return err
			case "stop":
				if err := checkPresentedStopDisk(space, boot.DiskID); err != nil {
					return err
				}
				if err := stopControllerSpace(cmd.Context(), boot, cmd.ErrOrStderr(), true); err != nil {
					return err
				}
				// A stopped VM is when a finished data disk grow is recorded.
				if err := settleDataDiskGrow(boot); err != nil {
					cliWarn(logging.Host, "data disk grow not recorded yet: %v", err)
				}
				return nil
			case "recreate", "destroy":
				if offered, ok := cmd.Context().Value(upgradeVMSelectionKey{}).(*spaceconfig.Bootstrap); ok && action == "recreate" {
					if err := validateUpgradeVMSelection(offered, boot); err != nil {
						return err
					}
				}
				force, _ := cmd.Flags().GetBool("force")
				if !force {
					prompt := fmt.Sprintf("destroy space %s, its persistent disk, accounts and declarations? [y/N]: ", space)
					if action == "recreate" {
						prompt = recreateSpaceQuestion(space)
					}
					ok, err := promptYesNo(cmd.Context(), prompt, cmd.InOrStdin(), cmd.ErrOrStderr())
					if err != nil {
						return err
					}
					if !ok {
						return asUserError(errors.New(action + " declined"))
					}
				}
				if action == "recreate" {
					updateImage, _ := cmd.Flags().GetBool("update-vm-image")
					rollbackImage, _ := cmd.Flags().GetBool("rollback-vm-image")
					if updateImage || rollbackImage || cmd.Flags().Changed("vm-image") {
						if err := recreateSpaceImage(cmd, boot); err != nil {
							return err
						}
						release()
						recreationAdvice(cmd.Context(), space, hostSessionRestartOffer(cmd, boot))
						return nil
					}
					if boot.ImageUpdate != nil {
						return vmhost.PendingImageUpdate(boot)
					}
					identity, err := controller.ExecutableIdentity()
					if err != nil {
						return err
					}
					if err := vmhost.CheckRetainedImage(cmd.Context(), boot, identity); err != nil {
						return err
					}
					if boot.DiskUUID == "" {
						return errors.New("initialization incomplete; run space start before recreating")
					}
					if err := vmhost.New().RequireAccountDisk(cmd.Context(), space, boot.DiskID); err != nil {
						return err
					}
					if err := requireReplacementMounts(askAboutFolders(cmd), boot); err != nil {
						return err
					}
				}
				var replaced uint64 // the deleted VM's system disk, when known
				if action == "recreate" {
					if inst, found, err := findSpaceInstance(cmd.Context(), space); err == nil && found {
						replaced = inst.Disk
					}
				}
				var resumeChat func()
				defer func() {
					if resumeChat != nil {
						resumeChat()
					}
				}()
				if action == "recreate" {
					ctx := cmd.Context()
					chat := vmhost.ChatReplacement{
						PrepareMedia: prepareChatMedia, Verify: verifyChatDataBeforeVMRemoval,
						Drain: drainBeforeDeployment, Control: controllerControl, Upgrade: isSpaceUpgrade(ctx),
						Failure: func(err error) (error, bool) {
							err = spaceUpgradeConnectionError(ctx, boot, err, false)
							return err, haltSpaceUpgrade(err)
						},
					}
					resume, err := chat.BeforeRemoval(ctx, boot, cmd.ErrOrStderr())
					if err != nil {
						return err
					}
					resumeChat = resume
				}
				if action == "destroy" {
					// Another space can refuse the disk's deletion. Find that
					// before this space's VM is gone.
					if err := vmhost.New().CheckAccountDiskDeletion(cmd.Context(), space, boot.DiskID); err != nil {
						return dataDiskKept(space, err)
					}
				}
				if err := deleteSpaceRuntime(cmd.Context(), space, cmd.ErrOrStderr()); err != nil {
					return err
				}
				resumeChat = nil // the old VM no longer exists
				if action == "destroy" {
					if err := vmhost.New().DeleteAccountDisk(cmd.Context(), boot.DiskID); err != nil {
						return dataDiskKept(space, err)
					}
					return purgeSpaceBundle(space)
				}
				if err := startControllerSpace(cmd.Context(), boot, vmhost.UpdateControllerOnReplacement(boot), nil, cmd.ErrOrStderr()); err != nil {
					return vmReplacementError(cmd.Context(), boot, err)
				}
				if err := recordChatDataVMRetirement(cmd.Context(), boot, cmd.ErrOrStderr()); err != nil {
					return err
				}
				if saved, err := spaceconfig.VMDiskBytes(boot.VM.Disk); err == nil && replaced != 0 && replaced != saved {
					cliInfo(logging.Host, "system disk %d → %d GiB (the saved setting)", replaced/spaceconfig.GiB, saved/spaceconfig.GiB)
				}
				release()
				recreationAdvice(cmd.Context(), space, hostSessionRestartOffer(cmd, boot))
				return nil
			}
			return errors.New("unknown space lifecycle action")
		})
	}
}

func lockHostLifecycle(cmd *cobra.Command, space string) (func(), error) {
	return spacelock.AcquireWithWait(cmd.Context(), space, true, func() {
		cliNotice(logging.Host, "Waiting for space %s lifecycle operation; Ctrl-C cancels.", space)
	})
}

// hostUID is the user running this command; tests replace it.
var hostUID = os.Getuid

// rootSpaceRefusal answers space create and space import run as root.
func rootSpaceRefusal(action, goos string) error {
	refusal := "yoloctl can't " + action + " a space as root. Run it as your normal user, without sudo"
	if goos == "linux" {
		refusal += "; that user needs read and write access to /dev/kvm"
	}
	return errors.New(refusal + ".")
}

func createControllerSpace(cmd *cobra.Command, space string) error {
	if err := layout.ValidateName("space", space); err != nil {
		return asUserError(err)
	}
	if exists, err := spaceconfig.Exists(space); err != nil {
		return err
	} else if exists {
		return asUserError(fmt.Errorf("space %s already exists; use space start, recreate or destroy", space))
	}
	workdir, _ := cmd.Flags().GetString("workdir")
	acct, _ := cmd.Flags().GetString("account")
	if err := account.ValidateName(acct); err != nil {
		return asUserError(err)
	}
	if strings.TrimSpace(workdir) == "" {
		return asUserError(errors.New("a default workdir is required: pass --workdir PATH"))
	}
	canonical, exists, err := canonicalizeTypedPath(workdir)
	if err != nil {
		return err
	}
	if err := requireFolderToShare(canonical); err != nil {
		return err
	}
	legacy, err := spaceconfig.New(space, canonical, acct)
	if err != nil {
		return err
	}
	legacy.AccountDiskInitializing = true
	if err := rejectSpaceHostPath(canonical, legacy); err != nil {
		return err
	}
	boot, settings, err := spaceconfig.Split(legacy, os.Getuid(), os.Getgid(), rand.Text())
	if err != nil {
		return err
	}
	boot.VM.Backend, _ = cmd.Flags().GetString("backend")
	if err := boot.SelectNewLimaHome(); err != nil {
		return err
	}
	if err := vmhost.ValidateNewInstancePaths(boot.VM.Backend, space); err != nil {
		return asUserError(err)
	}
	if err := checkFolderSlots(boot, "create", ""); err != nil {
		return asUserError(err)
	}
	boot.VM.NestedVirtualization, _ = cmd.Flags().GetString("nested-virtualization")
	if err := vmhost.ValidateNestedCreateRequest(boot.VM.NestedVirtualization, boot.VM.Backend, nestedHostFacts()); err != nil {
		return err
	}
	boot.VM.Memory, err = selectSpaceMemory(cmd)
	if err != nil {
		return err
	}
	boot.VM.CPUs, err = selectSpaceCPUs(cmd, boot.VM.Backend)
	if err != nil {
		return err
	}
	boot.VM.Disk, err = selectSpaceDisk(cmd, boot.VM.Backend, space)
	if err != nil {
		return err
	}
	boot.VM.DataDisk, err = selectSpaceDataDisk(cmd)
	if err != nil {
		return err
	}
	// Refuse adapter bounds before image preparation or any disk effect. The
	// concrete values are saved; later starts never measure the host again.
	if err := vmhost.ValidateBootSize(boot.VM); err != nil {
		return asUserError(err)
	}
	boot.VM.Image, _ = cmd.Flags().GetString("vm-image")
	err = cliRunStep(cmd.Context(), "Preparing VM image", func(ctx context.Context) error {
		var resolveErr error
		boot.VM.Image, resolveErr = vmhost.ResolveImage(ctx, boot.VM.Backend, boot.VM.Image)
		return resolveErr
	})
	if err != nil {
		return err
	}
	if err := boot.Validate(); err != nil {
		return err
	}
	boot.Bundle, err = controller.ExecutableIdentity()
	if err != nil {
		return err
	}
	if _, found, err := vmhost.New().LookupBackend(cmd.Context(), space, boot.VM.Backend); err != nil {
		return err
	} else if found {
		return asUserError(errors.New("space has an orphan VM; recover or remove it before creating a new space"))
	}
	if !exists {
		if err := os.MkdirAll(canonical, 0o755); err != nil {
			return err
		}
	}
	raw, err := strictyaml.Marshal(account.New(space, acct))
	if err != nil {
		return err
	}
	seed := &controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{acct: raw}, Boxes: map[string][]byte{}}
	if err := saveControllerSeed(space, seed); err != nil {
		return err
	}
	if err := boot.Save(); err != nil {
		return fmt.Errorf("bootstrap publication failed; initialization seed retained: %w", err)
	}
	saved := func(err error) error {
		if canceled := cmd.Context().Err(); errors.Is(canceled, context.Canceled) {
			return fmt.Errorf("%w. Space %s is saved. To finish creating it, run yoloctl space start %s", canceled, space, space)
		}
		return err
	}
	// Publish ownership before allocating anything. An interrupted allocation
	// remains discoverable through this boot record, never an orphan disk.
	if err := cliRunStep(cmd.Context(), "Allocating data disk", func(ctx context.Context) error { return vmhost.New().CreateAccountDisk(ctx, boot.DiskID) }); err != nil {
		return saved(fmt.Errorf("allocate data disk (bootstrap retained; inspect before retrying): %w", err))
	}
	if err := startControllerSpace(cmd.Context(), boot, false, seed, cmd.ErrOrStderr()); err != nil {
		return saved(err)
	}
	if err := retireControllerSeed(space); err != nil {
		return err
	}
	noStart, _ := cmd.Flags().GetBool("no-start")
	if noStart {
		return stopControllerSpace(cmd.Context(), boot, cmd.ErrOrStderr(), false)
	}
	return nil
}

func saveControllerSeed(space string, seed *controller.StoreBundle) error {
	dir, err := layout.SpaceBundleDir(space)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(seed)
	if err != nil {
		return err
	}
	return safepath.WriteFile(dir, ".initialize.json", raw, 0o600)
}

func loadControllerSeed(space string) (*controller.StoreBundle, error) {
	dir, err := layout.SpaceBundleDir(space)
	if err != nil {
		return nil, err
	}
	raw, err := safepath.ReadFile(dir, ".initialize.json", 64<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var seed controller.StoreBundle
	if err := decodeBoundedJSON(bytes.NewReader(raw), &seed, 64<<20); err != nil {
		return nil, err
	}
	return &seed, nil
}

func retireControllerSeed(space string) error {
	dir, err := layout.SpaceBundleDir(space)
	if err != nil {
		return err
	}
	for _, name := range []string{".initialize.json", "import-state.tar"} {
		if err := safepath.RemoveFile(dir, name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func newSpaceOperationCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "operation SPACE [ID]", Short: "Inspect recorded controller mutation outcomes", Args: cobra.RangeArgs(1, 2),
		Long: "Inspect recorded controller operations. An operation without a proven result is interrupted, with an observation of current state when available. Current state never proves historical success. Nothing is replayed. Interrupted operations hold nothing. Running operations still exclude conflicting work.",
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 2 {
				id = args[1]
			}
			boot, err := checkControllerSpace(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			payload, _ := json.Marshal(struct {
				ID string `json:"id"`
			}{id})
			req := controller.Request{ID: rand.Text(), Method: "control.status", Space: boot.Name, Dash: -1, Payload: payload}
			if id == "" {
				req.Method = "control.receipts"
			}
			return callHostController(cmd.Context(), boot, req, controller.ClientIO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()})
		},
	}
	return cmd
}

// Tests replace the media fetch to exercise replacement without network access.
var prepareChatMedia func(context.Context) error
