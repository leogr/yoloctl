package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/storagegc"
	"github.com/leogr/yoloctl/internal/termio"
)

type warmKey struct{}
type warmGateKey struct{}
type imageWarmState struct {
	box              string
	changeImage      string // the command that gives a saved box another image
	probes           map[string]npmProbeEntry
	probeEnabled     bool
	snapshot         string
	imagesEnabled    bool
	call             controller.ImageCall
	entries          map[string]warmImage
	force            bool
	applied          bool
	recreateApproved bool
	enabled          bool
	desired          *agentbox.Config
	desiredRef       string
	imagePrepare     *agentboximage.ComposedPreparation
}
type warmImage struct {
	context agentboximage.PreparedContext
	pin     controller.PinnedImage
	local   *nativeLocalImage
}
type imageWarmNeeded struct {
	prepared agentboximage.PreparedContext
	retain   bool
	composed *agentboximage.ComposedPreparation
}

func (e *imageWarmNeeded) Error() string { return "image preparation required before apply" }
func sameContext(a, b agentboximage.PreparedContext) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
func imageWarmPending(err error) bool { var e *imageWarmNeeded; return errors.As(err, &e) }

// publishesPreparedImages reports the pass of image pull or refresh that
// returns with prepared images to publish.
func publishesPreparedImages(ctx context.Context, path string) bool {
	state, ok := ctx.Value(warmKey{}).(*imageWarmState)
	return ok && (path == "image pull" || path == "image refresh") && len(state.entries) != 0
}

func warmingPath(path string) bool {
	switch path {
	case "box create", "box copy", "box recreate", "box restart", "box set", "box start", "box reconcile", "box attach", "attach", "port forward", "port unforward", "image build", "image prepare", "image refresh", "image pull":
		return true
	}
	return false
}

// Called under the ordinary native locks, after read-only refusal checks and
// before any declaration or runtime effect. A miss unwinds every guard; the
// worker driver prepares outside the locks, then re-enters current validation.
func warmBoxBeforeEffects(ctx context.Context, c *container.Client, cfg *agentbox.Config, persisted bool) error {
	return warmBoxBeforeEffectsWithFeatures(ctx, c, cfg, persisted, agentbox.RuntimeFeatures)
}

func warmBoxBeforeEffectsWithFeatures(ctx context.Context, c *container.Client, cfg *agentbox.Config, persisted bool, features func(*agentbox.Config) ([]string, error)) error {
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	if state == nil || !state.enabled {
		return nil
	}
	if err := state.checkBoxBeforeEffects(ctx, c, cfg, persisted, features); err != nil {
		return err
	}
	return state.beginBoxApply(ctx, cfg)
}

// A batch can prepare each box without marking the worker applied before
// the batch's own effect gate has admitted all of its replacements.
func (state *imageWarmState) checkBoxBeforeEffects(ctx context.Context, c *container.Client, cfg *agentbox.Config, persisted bool, features func(*agentbox.Config) ([]string, error)) error {
	state.box, state.changeImage = cfg.Name, ""
	if persisted {
		state.changeImage = changeImageCommand(cfg.Space, cfg.Name)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if member, _ := ctx.Value(teamRevocationPreviewKey{}).(string); member != "" {
		if err := agentbox.ValidatePlannedChatRevocation(cfg, member); err != nil {
			return err
		}
	} else {
		if _, err := agentbox.ComposePolicy(cfg); err != nil {
			return err
		}
		if err := agentbox.ValidateChatDeclaration(cfg); err != nil {
			return err
		}
	}
	return state.checkBoxImageBeforeEffects(ctx, c, cfg, persisted, features)
}

func (state *imageWarmState) checkBoxImageBeforeEffects(ctx context.Context, c *container.Client, cfg *agentbox.Config, persisted bool, features func(*agentbox.Config) ([]string, error)) error {
	if !currentControllerPrincipal(ctx).Admin() && cfg.Privileged {
		if !persisted {
			if err := guardOperatorPrivilegedCreate(ctx, cfg); err != nil {
				return err
			}
		} else {
			details, inspectErr := c.Inspect(ctx, cfg.Name)
			// After a restart's own stop this checks that restart's start,
			// which its context authorizes for exactly this container.
			launch := launchRecreate
			if _, restarting := ctx.Value(privilegedRestartKey{}).(privilegedRestart); restarting {
				launch = launchStart
			}
			if err := guardPrivilegedLaunch(ctx, cfg, launch, details, inspectErr); err != nil {
				return err
			}
		}
	}
	validation := *cfg
	validation.Mounts = append([]agentbox.Mount(nil), cfg.Mounts...)
	if _, err := validateAgentboxRuntime(ctx, c, &validation, persisted); err != nil {
		return err
	}
	candidates, err := features(cfg)
	if err != nil {
		return err
	}
	plan, err := cfg.FeaturePlan()
	if err != nil {
		return err
	}
	prep, err := agentboximage.PrepareComposed(ctx, cfg.Image, candidates, agentboximage.Options{FeaturePlan: plan, Force: state.force})
	if err != nil {
		return err
	}
	state.desiredRef = prep.DesiredRef
	if !state.applied {
		if _, err := state.call(ctx, controller.ImageRequest{Action: "check-desired", Reference: prep.DesiredRef}); err != nil {
			return err
		}
	}
	if err := state.requireNpmProbe(cfg.Agent); err != nil {
		return err
	}
	if !state.imagesEnabled && !nativeCreationImagePreparation(ctx) {
		return nil
	}
	return requireWarmImage(ctx, c, prep)
}

func (state *imageWarmState) beginBoxApply(ctx context.Context, cfg *agentbox.Config) error {
	state.desired = cfg
	if gate, ok := ctx.Value(warmGateKey{}).(func() error); ok {
		if err := gate(); err != nil {
			return err
		}
	}
	state.applied = true
	return nil
}
func requireWarmImage(ctx context.Context, c *container.Client, p agentboximage.PreparedContext) error {
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	if state == nil {
		if nativeCreationImagePreparation(ctx) {
			return errors.New("native image preparation requires its controller worker")
		}
		return nil
	}
	if entry, ok := state.entries[p.DesiredRef]; ok && sameContext(entry.context, p) {
		if entry.local != nil {
			return state.validateNativeLocalImage(ctx, entry)
		}
		if _, err := state.call(ctx, controller.ImageRequest{Action: "validate", JobID: entry.pin.JobID}); err == nil {
			return nil
		} else if nativeCreationImagePreparation(ctx) {
			return err
		}
		delete(state.entries, p.DesiredRef)
	}
	if nativeCreationImagePreparation(ctx) {
		if state.applied {
			return errors.New("native image recipe changed after apply began")
		}
		return &imageWarmNeeded{prepared: p, retain: true}
	}
	// Unmanaged no-install bases retain the explicitly locked cold pull path.
	if len(p.Recipe.Dockerfile) == 0 && p.DesiredRef != agentboximage.RefAgentbox {
		return nil
	}
	if !p.Recipe.Force {
		present, err := c.ImagePresent(ctx, p.DesiredRef)
		if err != nil {
			return err
		}
		if present {
			return nil
		}
	}
	if state.applied {
		return errors.New("image recipe changed after apply began")
	}
	return &imageWarmNeeded{prepared: p}
}

// Finish progress while the preparation-needed stack has unwound all native
// guards, before the worker re-enters its apply pass. A slow client may wait
// here without holding the space/entity locks or blocking another image job.
func (s *imageWarmState) prepare(ctx context.Context, p agentboximage.PreparedContext) error {
	if err := s.prepareImages(ctx, p); err != nil {
		return err
	}
	_, err := s.call(ctx, controller.ImageRequest{Action: "prepared"})
	return err
}

// localImage reports whether this space holds ref completely. An incomplete
// copy of one of our images counts as missing.
func (s *imageWarmState) localImage(ctx context.Context, ref string) (bool, error) {
	reply, err := s.call(ctx, controller.ImageRequest{Action: "resolve-local", Reference: ref})
	return err == nil && !reply.LocalMissing, err
}

// managedBase names the image that p builds on when it asks for our base: the
// local one, or the private result of building it now.
func (s *imageWarmState) managedBase(ctx context.Context, p agentboximage.PreparedContext) (string, error) {
	present, err := s.localImage(ctx, agentboximage.RefAgentbox)
	if err != nil {
		return "", err
	}
	if present {
		return agentboximage.RefAgentbox, nil
	}
	base, err := agentboximage.PrepareManagedBase(false)
	if err != nil {
		return "", err
	}
	if err = s.prepareImages(ctx, base); err != nil {
		return "", err
	}
	// The recursive base changed the request's quiet-phase label. Restore
	// the composed destination before its resolution and solve can wait.
	if _, err := s.call(ctx, preparingRequest(p, s.box)); err != nil {
		return "", err
	}
	return s.entries[base.DesiredRef].pin.Reference, nil
}

// buildInput names the local image or registry reference behind one input.
// Our base also answers to the name earlier builds gave it. Any other name in
// our repositories is an image of this space or missing.
func (s *imageWarmState) buildInput(ctx context.Context, p agentboximage.PreparedContext, ref string, missing error) (string, error) {
	if imagename.Current(ref) == agentboximage.RefAgentbox {
		return s.managedBase(ctx, p)
	}
	if imagename.Reserved(ref) {
		present, err := s.localImage(ctx, ref)
		if err == nil && !present {
			err = missing
		}
		return ref, err
	}
	return ref, nil
}

func (s *imageWarmState) prepareImages(ctx context.Context, p agentboximage.PreparedContext) error {
	if _, err := s.call(ctx, preparingRequest(p, s.box)); err != nil {
		return err
	}
	if len(p.Recipe.Dockerfile) == 0 {
		base, err := agentboximage.PrepareManagedBase(s.force)
		if err != nil {
			return err
		}
		if err = s.prepareImages(ctx, base); err != nil {
			return err
		}
		entry := s.entries[base.DesiredRef]
		entry.context = p
		s.entries[p.DesiredRef] = entry
		return nil
	}
	// Managed base and composed image are separate input nodes; never occupy
	// a composed slot while waiting for the base's slot.
	pull := p.Recipe.Builder == "pull/1"
	baseRef := p.BaseRef
	if !pull {
		missing := missingBuildImage(p.BaseRef)
		if s.box != "" {
			missing = missingBoxImage(p.BaseRef, s.changeImage)
		}
		var err error
		if baseRef, err = s.buildInput(ctx, p, p.BaseRef, missing); err != nil {
			return err
		}
	}
	resolved, err := s.call(ctx, controller.ImageRequest{Action: "resolve", Reference: baseRef, Remote: pull})
	if err != nil {
		return err
	}
	recipe, err := p.BindBase(resolved.Digest, resolved.Platform)
	if err != nil {
		return err
	}
	recipe.BaseReference = baseRef
	inputs, err := imagejob.DockerfileImages(recipe)
	if err != nil {
		return err
	}
	baseCanonical, err := imagejob.CanonicalReference(imagename.Current(p.BaseRef))
	if err != nil {
		return err
	}
	uses := map[string]int{}
	for _, input := range inputs {
		uses[input.Reference]++
	}
	type resolvedInput struct{ source, digest string }
	resolvedDeps := map[string]resolvedInput{}
	for i, input := range inputs {
		if imagename.Reserved(input.Reference) && input.Platform != resolved.Platform {
			return foreignPlatformImage(input.Reference, resolved.Platform)
		}
		if imagename.Current(input.Reference) == baseCanonical && input.Platform == resolved.Platform && uses[input.Reference] == 1 {
			inputs[i].Source = baseRef
			inputs[i].Digest = resolved.Digest
			continue
		}
		// A registry index binds every platform of a multi-platform source to
		// one immutable locator. A native-only local manifest cannot stand in
		// for an explicitly foreign FROM platform.
		name := imagename.Current(input.Reference)
		dep, ok := resolvedDeps[name]
		if !ok {
			source, err := s.buildInput(ctx, p, name, missingBuildImage(name))
			if err != nil {
				return err
			}
			reply, err := s.call(ctx, controller.ImageRequest{Action: "resolve", Reference: source, Remote: !imagename.Reserved(source) && (uses[input.Reference] > 1 || input.Platform != resolved.Platform)})
			if err != nil {
				return err
			}
			dep = resolvedInput{source: source, digest: reply.Digest}
			resolvedDeps[name] = dep
		}
		inputs[i].Source, inputs[i].Digest = dep.source, dep.digest
	}

	recipe.Images = inputs

	result, err := s.call(ctx, controller.ImageRequest{Action: "acquire", Recipe: recipe})
	if err != nil {
		return err
	}
	s.entries[p.DesiredRef] = warmImage{context: p, pin: result.Pin}
	return nil
}
func (s *imageWarmState) consume(ctx context.Context, p agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
	entry, ok := s.entries[p.DesiredRef]
	if !ok {
		if nativeCreationImagePreparation(ctx) {
			return agentboximage.RuntimeImage{}, true, errors.New("native image consumption lacks its retained preparation")
		}
		return agentboximage.RuntimeImage{}, false, nil
	}
	if entry.local != nil {
		if !sameContext(entry.context, p) {
			return agentboximage.RuntimeImage{}, true, errors.New("local image recipe changed before consumption")
		}
		if err := s.validateNativeLocalImage(ctx, entry); err != nil {
			return agentboximage.RuntimeImage{}, true, err
		}
		return agentboximage.RuntimeImage{Reference: entry.pin.Digest, Models: entry.pin.Models, ModelError: entry.pin.ModelError}, true, nil
	}
	// Force is consumed once; Create must never build a second refresh.
	compare := p
	compare.Recipe.Force = entry.context.Recipe.Force
	compare.Recipe.NoCache = entry.context.Recipe.NoCache
	if !sameContext(entry.context, compare) {
		return agentboximage.RuntimeImage{}, true, errors.New("prepared image recipe changed before consumption")
	}
	if !agentboximage.IsImagePreview(ctx) {
		if err := s.publishPrepared(ctx, p, entry); err != nil {
			return agentboximage.RuntimeImage{}, true, err
		}
	}
	// nerdctl v2.4.5 resolves a bare OCI target digest through its image
	// walker. A name@digest needs a separate alias, deliberately not exported.
	return agentboximage.RuntimeImage{Reference: entry.pin.Digest, Models: entry.pin.Models, ModelError: entry.pin.ModelError}, true, nil
}
func runPreparedControllerWorker(ctx context.Context, work controller.WorkerInput, state *imageWarmState, execute func(context.Context, controller.WorkerInput) error) error {
	// The inherited view belongs to the whole request. A preparation miss
	// returns from execute before retrying, but must retain this channel and
	// any queued input for the next pass and eventual session attachment.
	if work.Request.View {
		view, err := termio.ViewFile(5)
		if err != nil {
			return err
		}
		defer func() { _ = view.Close() }()
		ctx = context.WithValue(ctx, controllerViewKey{}, view)
	}
	if work.Request.HostTerminal {
		ctx = context.WithValue(ctx, hostTerminalKey{}, true)
	}
	ctx = context.WithValue(ctx, warmKey{}, state)
	// Set and edit read the run before image preparation. Keep that identity
	// through the unlocked build, while each re-entry recomputes its plan.
	if work.Request.Method == "box.set" || work.Request.Method == "box.edit.apply" {
		ctx = container.WithExpectedRuns(ctx)
	}
	ctx = agentboximage.WithPreparedImage(ctx, state.consume)
	imageLoops := make(map[string]int)
	probeLoops := 0
	var owedWarning func()
	ctx = context.WithValue(ctx, startModeWarningOwedKey{}, &owedWarning)
	defer func() {
		if owedWarning != nil {
			owedWarning()
		}
	}()
	for {
		owedWarning = nil
		err := execute(ctx, work)
		var image *imageWarmNeeded
		var probe *npmProbeNeeded
		if errors.As(err, &image) {
			retryKey := ""
			if work.Request.Method == chatDataUpgradeMethod {
				// The approved migration may prepare distinct images for
				// several boxes. Bound repeated misses for each target.
				retryKey = state.box
			}
			if imageLoops[retryKey] >= 2 {
				return errors.New("image inputs changed repeatedly before apply; retry the command")
			}
			imageLoops[retryKey]++
			prepare := state.prepare
			if image.retain {
				prepare = state.prepareNativeCreationImage
			}
			prepared := image.prepared
			if image.composed != nil {
				prepared, err = image.composed.BuildContext(ctx)
				if err != nil {
					return err
				}
			}
			if err := prepare(ctx, prepared); err != nil {
				return err
			}
			if image.composed != nil {
				state.imagePrepare = image.composed
			}
			continue
		}
		if errors.As(err, &probe) {
			if probeLoops >= 2 {
				return errors.New("npm profile changed repeatedly before apply; retry the command")
			}
			probeLoops++
			if err := state.prepareNpmProbe(ctx, probe); err != nil {
				return err
			}
			continue
		}
		return err
	}
}

type controllerImageBackend interface {
	controller.ImageBackend
	controller.ImageService
	Configure(func(context.Context, controller.ImageRecipe) error, func(context.Context) error)
	ConfigureLegacy(*controller.Server, string)
	Sweep(context.Context, []controller.Receipt) error
	Close()
}

var newControllerImageBackend = func(ctx context.Context) (controllerImageBackend, error) {
	return controller.NewNativeImageBackend(ctx)
}

func startControllerImages(serviceCtx, ctx context.Context, s *controller.Server, recovered ...bool) (func(), error) {
	backend, err := newControllerImageBackend(ctx)
	if err != nil {
		return nil, err
	}
	client := container.New(s.Hello.Space)
	// Controller preparation cleanup is a separate brief native transaction;
	// no space-lock holder ever waits for a slot or a build.
	backend.Configure(func(ctx context.Context, r controller.ImageRecipe) error {
		disk, err := storagegc.RootDisk()
		if err != nil {
			return err
		}
		run := func(ctx context.Context, permit func() error) error {
			refs := s.Images.RetainedReferences()
			refs = append(refs, r.BaseReference)
			return runImagePreflightProcess(ctx, refs, disk.Low(), s.Receipts.Dir, permit)
		}
		if disk.Low() {
			return s.Images.Cleanup(ctx, run)
		}
		return run(ctx, nil)
	}, client.EnsureBuilder)
	incarnation, err := imageVMIncarnation(s.DiskID)
	if err != nil {
		backend.Close()
		return nil, err
	}
	backend.ConfigureLegacy(s, incarnation)
	jobs, err := controller.NewImageJobs(serviceCtx, s, backend, incarnation, runtime.NumCPU())
	if err != nil {
		backend.Close()
		return nil, err
	}
	if len(recovered) == 0 || recovered[0] {
		records, err := s.Receipts.List()
		if err != nil {
			backend.Close()
			return nil, err
		}
		if err := backend.Sweep(ctx, records); err != nil {
			backend.Close()
			return nil, err
		}
		if err := s.RemoveEndedImageOrphans(incarnation); err != nil {
			backend.Close()
			return nil, err
		}
	}
	s.Images = jobs
	var once sync.Once
	return func() { once.Do(backend.Close) }, nil
}

// warmManualImage publishes the image a command names, once the controller has
// prepared it. The first pass only asks for that preparation.
func warmManualImage(ctx context.Context, p agentboximage.PreparedContext) error {
	if err := controller.ValidatePublicImageReference(p.DesiredRef); err != nil {
		return err
	}
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	if state == nil {
		return errors.New("image preparation requires the running space controller")
	}
	if !state.applied {
		if _, err := state.call(ctx, controller.ImageRequest{Action: "check-desired", Reference: p.DesiredRef}); err != nil {
			return err
		}
	}
	entry, ok := state.entries[p.DesiredRef]
	if !ok || !sameContext(entry.context, p) {
		if state.applied {
			return errors.New("image changed after apply permission")
		}
		return &imageWarmNeeded{prepared: p}
	}
	if gate, ok := ctx.Value(warmGateKey{}).(func() error); ok {
		if err := gate(); err != nil {
			return err
		}
	}
	state.applied = true
	// Publication is separately permitted under the native space lock.
	return state.publishPrepared(ctx, p, entry)
}

func runImagePreflightProcess(ctx context.Context, refs []string, cleanup bool, receipts string, permit func() error) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(imagePreflightInput{References: refs, Cleanup: cleanup, ReceiptsDir: receipts, CleanupID: controller.ImageCleanupID(ctx)})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, "controller-internal", "image-preflight")
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C.UTF-8", spaceenv.ContextEnv + "=" + spaceenv.ContextPath}
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stderr = os.Stderr
	return runImagePreflightCommand(ctx, cmd, permit)
}

func gateWithoutImageBuild(ctx context.Context) error {
	if gate, ok := ctx.Value(warmGateKey{}).(func() error); ok {
		return gate()
	}
	return nil
}

// The child announces its held native guard over private inherited pipes;
// stdout/stderr and input JSON can never grant cleanup permission.
func runImagePreflightCommand(ctx context.Context, cmd *exec.Cmd, permit func() error) (result error) {
	// Only a returned worker result establishes a known refusal. Journal text,
	// a signal, cancellation, or an exit without a result cannot do so.
	output := &imagePreflightOutput{}
	cmd.Stdout = output
	defer func() {
		exit, ok := result.(*exec.ExitError)
		if !ok || exit.ExitCode() != exitRuntime || ctx.Err() != nil || output.overflow {
			return
		}
		var reply imagePreflightResult
		if decodeBoundedJSON(bytes.NewReader(output.data), &reply, controller.MaxDocument) == nil && reply.Error != "" {
			result = &controller.ImageBuildFailure{Cause: errors.New(reply.Error)}
		}
	}()
	if permit == nil {
		return waitStorageGCProcess(ctx, cmd)
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = readyR.Close() }()
	defer func() { _ = readyW.Close() }()
	permitR, permitW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = permitR.Close() }()
	defer func() { _ = permitW.Close() }()
	cmd.ExtraFiles = []*os.File{readyW, permitR}
	done := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { _ = readyR.Close(); _ = permitW.Close() })
	defer stop()
	go func() {
		defer func() { _ = permitW.Close() }()
		var signal [1]byte
		if _, err := io.ReadFull(readyR, signal[:]); err != nil {
			done <- nil
			return
		}
		if signal[0] != 1 {
			done <- errors.New("invalid cleanup lock checkpoint")
			return
		}
		if err := permit(); err != nil {
			done <- err
			return
		}
		_, err := permitW.Write([]byte{1})
		done <- err
	}()
	err = waitStorageGCProcessStarted(ctx, cmd, func() { _ = readyW.Close(); _ = permitR.Close() })
	// Start failure or a child exiting before its checkpoint must unblock read.
	_ = readyW.Close()
	_ = readyR.Close()
	_ = permitW.Close()
	if permitErr := <-done; permitErr != nil {
		return errors.Join(err, permitErr)
	}
	return err
}

// Drain oversized output without retaining it or treating a partial result as
// complete. Named storage prevents io.Copy from bypassing Write via ReaderFrom.
type imagePreflightOutput struct {
	data     []byte
	overflow bool
}

func (w *imagePreflightOutput) Write(p []byte) (int, error) {
	keep := min(len(p), controller.MaxDocument-len(w.data))
	w.data = append(w.data, p[:keep]...)
	w.overflow = w.overflow || keep != len(p)
	return len(p), nil
}

// Keep every warm output private until this consumer's ordinary apply. A
// composed job may have required a newly built managed base; retain and publish
// that base under its canonical name as well, before releasing either pin.
func (s *imageWarmState) publishPrepared(ctx context.Context, p agentboximage.PreparedContext, entry warmImage) error {
	if entry.local != nil {
		return s.validateNativeLocalImage(ctx, entry)
	}
	type publication struct {
		reference string
		pin       controller.PinnedImage
	}
	var outputs []publication
	if p.BaseRef == agentboximage.RefAgentbox && p.DesiredRef != agentboximage.RefAgentbox {
		if base, ok := s.entries[agentboximage.RefAgentbox]; ok && base.local == nil {
			outputs = append(outputs, publication{agentboximage.RefAgentbox, base.pin})
		}
	}
	outputs = append(outputs, publication{p.DesiredRef, entry.pin})
	writes := make([]controller.Resource, 0, len(outputs))
	for _, output := range outputs {
		writes = append(writes, controller.Resource{Kind: controller.ResourceImages, Name: output.reference})
	}
	// Expand the whole footprint before the first publication, including when
	// either destination is held. Workers still cannot publish directly.
	if err := controller.ExpandEffects(ctx, writes...); err != nil {
		return err
	}
	for _, output := range outputs {
		if _, err := s.call(ctx, controller.ImageRequest{Action: "publish", JobID: output.pin.JobID, Reference: output.reference}); err != nil {
			return err
		}
	}
	return nil
}

// preparingRequest announces an image: its reference, box and, for a
// composed image, the first feature names with the count of the others.
func preparingRequest(p agentboximage.PreparedContext, box string) controller.ImageRequest {
	names, more := controller.ProgressFeatureNames(p.Features)
	return controller.ImageRequest{Action: "preparing", Reference: p.DesiredRef, Box: box, Features: names, MoreFeatures: more}
}

// preparationPending: the pass changed nothing and asks for an image or an npm
// version before the command runs again.
func preparationPending(err error) bool {
	var probe *npmProbeNeeded
	return imageWarmPending(err) || errors.As(err, &probe)
}
