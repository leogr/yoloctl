package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/leogr/yoloctl/internal/accountstate"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/catalogsnapshot"
	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/workercheckpoint"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/sys/unix"
)

// These are operation identities, not shell commands. New commands require an
// explicit entry and an explicit operator authorization decision.
var controllerOperations = map[string]controller.Operation{
	"box.files.export":      {}, // host-only streamed recovery; no box/operator authority
	"audit.status":          {},
	"audit.rules.list":      {},
	"audit.rules.import":    {Mutates: true, EffectGated: true, Footprint: controller.FootprintAudit},
	"audit.rules.remove":    {Mutates: true, EffectGated: true, Footprint: controller.FootprintAudit},
	"audit.rules.edit":      {Mutates: true, EffectGated: true, Footprint: controller.FootprintAudit},
	"audit.logs":            {},
	"audit.export":          {},
	"audit.enable":          {Mutates: true, EffectGated: true, Footprint: controller.FootprintAudit},
	"audit.disable":         {Mutates: true, EffectGated: true, Footprint: controller.FootprintAudit},
	"chat.artifact.upload":  {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.choice-operators": {}, // host-only, read-only: verified chat operator history
	"chat.artifact.read":    {}, // host-only, read-only: one confined artifact download
	"chat.channel.list":     {BoxAllowed: true},
	"chat.channel.catalog":  {BoxAllowed: true},
	"chat.channel.create":   {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.add":      {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.remove":   {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.open":     {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.close":    {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.delete":   {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.archive":  {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.restore":  {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.channel.purge":    {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.stream":           {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.status":           {BoxAllowed: true},
	chatMigrateMethod:       {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox | controller.FootprintPorts},
	chatDataUpgradeMethod:   {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox | controller.FootprintPorts | controller.FootprintImages},
	"chat.ensure":           {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox | controller.FootprintImages | controller.FootprintPorts},
	"chat.enroll":           {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox},
	"chat.revoke":           {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox},
	"chat.connect":          {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox},
	"chat.disconnect":       {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox},
	"chat.nickname":         {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox},
	"chat.attach-target":    {},
	"chat.state.get":        {},
	"chat.state.ensure":     {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"chat.state.enroll":     {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat | controller.FootprintBox},
	"chat.state.revoke":     {Mutates: true, EffectGated: true, Footprint: controller.FootprintChat},
	"control.complete":      {BoxAllowed: true},
	"box.create":            {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},

	"box.create-team-preview": {},
	"box.copy-team-preview":   {},
	"box.set-team-preview":    {},
	"box.edit-team-preview":   {},

	templatePreviewMethod:   {BoxAllowed: true},
	"box.template.list":     {BoxAllowed: true},
	"box.template.show":     {BoxAllowed: true},
	"box.role.show":         {BoxAllowed: true},
	"box.copy":              {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.start":             {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.stop":              {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages, Beside: true},
	"box.restart":           {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.cache.clear":       {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox},
	"box.destroy":           {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.recreate":          {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.list":              {BoxAllowed: true},
	"box.show":              {BoxAllowed: true},
	"box.session":           {BoxAllowed: true},
	"box.inspect":           {BoxAllowed: true},
	"box.exec-attach":       {BoxAllowed: true},
	"box.exec-list":         {BoxAllowed: true},
	"box.exec-mirror":       {BoxAllowed: true},
	"box.exec":              {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox},
	"box.attach":            {BoxAllowed: true, Mutates: true, EffectGated: true, OwnedSetup: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.logs":              {BoxAllowed: true},
	"box.reconcile":         {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.diff":              {BoxAllowed: true},
	"box.edit.get":          {BoxAllowed: true},
	"box.edit.apply":        {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"box.copy-source":       {BoxAllowed: true},
	"box.inventory":         {BoxAllowed: true},
	"box.run-target":        {}, // host-only read for a host TUI's Run chips
	"box.drift":             {},
	"box.set":               {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"account.create":        {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount},
	"account.list":          {},
	"account.show":          {},
	"account.edit.get":      {},
	"account.edit.apply":    {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount},
	"account.destroy":       {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount | controller.FootprintPorts | controller.FootprintBox | controller.FootprintChat},
	"account.secret.set":    {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount},
	"account.secret.unset":  {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount},
	"account.secret.list":   {},
	"account.auth.import":   {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount},
	"account.auth.status":   {},
	"account.observe":       {Mutates: true, EffectGated: true, Footprint: controller.FootprintAccount},
	"port.forward":          {Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"port.unforward":        {Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	"port.list":             {},
	"image.build":           {Mutates: true, EffectGated: true, Footprint: controller.FootprintImages},
	"image.prepare":         {Mutates: true, EffectGated: true, Footprint: controller.FootprintImages},
	"image.pull":            {Mutates: true, EffectGated: true, Footprint: controller.FootprintImages},
	"image.refresh":         {Mutates: true, EffectGated: true, Footprint: controller.FootprintImages},
	"image.prune":           {Mutates: true, EffectGated: true, Footprint: controller.FootprintImages},
	"image.list":            {},
	"image.inventory":       {},
	"agent.update":          {Mutates: true, EffectGated: true, Footprint: controller.FootprintBox},
	"agent.status":          {},
	"space.settings":        {},
	"space.inventory":       {},
	"space.workdirs":        {},
	"space.telemetry":       {},
	"space.storage":         {},
	"space.storage.set":     {Mutates: true, EffectGated: true, Footprint: controller.FootprintGlobal},
	"space.validate-grants": {},

	upgradeReviewInventoryMethod: {},
	upgradeStopMethod:            {Mutates: true, EffectGated: true, Footprint: controller.FootprintBox | controller.FootprintPorts | controller.FootprintChat | controller.FootprintImages},
	upgradeDeclarationsMethod:    {Mutates: true, EffectGated: true, Footprint: controller.FootprintBox},
}

type controllerReleaseKey struct{}
type controllerSessionKey struct{}
type controllerRequestKey struct{}
type controllerOwnedSetupKey struct{}

// controllerRequestID is the controller request this worker serves, or "".
func controllerRequestID(ctx context.Context) string {
	id, _ := ctx.Value(controllerRequestKey{}).(string)
	return id
}

// runControllerInternal is entered before the public CLI and is only usable
// by privileged Linux VM infrastructure. No public RPC exposes these actions.
func runControllerInternal(ctx context.Context, args []string) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("controller infrastructure requires VM root")
	}
	if len(args) != 1 {
		return errors.New("one controller infrastructure action is required")
	}
	// Only this fixed serve entry consumes the launch ABI. Unknown old-image
	// descriptors remain untouched; optional proof failure preserves startup.
	// Capture precedes LoadRuntime/other descriptor allocation. Keep the
	// candidate separate from Server.PIDAnchor until composed admission review.
	if args[0] == "serve" {
		candidate := captureControllerLaunchCandidate(consumeEarlyControllerLaunch)
		defer func() { _ = candidate.Close() }()
		ctx = context.WithValue(ctx, controllerLaunchCandidateKey{}, candidate)
	}
	switch args[0] {
	case accountstate.GuestAction:
		// One account-storage request. It needs no controller context: a
		// fresh space initializes its disk with it before any exists.
		if err := accountstate.ServeGuest(os.Stdin, os.Stdout); err != nil {
			// Never print the request, its data or native file contents.
			_, _ = fmt.Fprintln(os.Stderr, "account storage operation failed:", err)
			return execStatusReported{err}
		}
		return nil
	case "restore-store":
		return restoreNativeSpace(ctx, os.Stdin)
	case "deploy":
		var deployment controllerDeployment
		if err := decodeBoundedJSON(os.Stdin, &deployment, 64<<20); err != nil {
			return err
		}
		return deployController(ctx, deployment)
	case "install-service":
		if err := configureBuildkitGC(ctx); err != nil {
			return err
		}
		if err := atomicfile.Write("/etc/systemd/system/"+controller.ServiceName, []byte(controller.ServiceUnit), 0o644); err != nil {
			return err
		}
		if err := exec.CommandContext(ctx, "systemctl", "daemon-reload").Run(); err != nil {
			return err
		}
		return exec.CommandContext(ctx, "systemctl", "enable", controller.ServiceName).Run()
	case "bootstrap":
		var c spaceenv.Context
		if err := decodeBoundedJSON(os.Stdin, &c, controller.MaxDocument); err != nil {
			return err
		}
		if err := c.Validate(); err != nil {
			return err
		}
		bundle, err := controller.ExecutableIdentity()
		if err != nil || bundle != c.Bundle {
			return errors.New("bootstrap and installed controller builds differ")
		}
		if err := os.MkdirAll("/etc/yoloctl", 0o755); err != nil {
			return err
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return safepath.WriteFile("/etc", "yoloctl/controller.json", raw, 0o600)
	case "connect":
		return connectController(ctx)
	case retainedChatInventoryAction:
		return runRetainedChatInventory(ctx, os.Stdin, os.Stdout)
	}
	// Exact worker intake claims infrastructure before runtime child execution.
	if args[0] == "worker" {
		return runControllerWorker(ctx)
	}
	if err := loadControllerActionRuntime(ctx, args[0], controller.LoadRuntime, controller.PrepareRuntimeForLifecycle); err != nil {
		return err
	}
	switch args[0] {
	case "image-preflight":
		return imagePreflightWorker(ctx)
	case "export-store", "export-store-stop-chat":
		return exportNativeSpace(ctx, os.Stdout, args[0] == "export-store-stop-chat")
	case "store-state":
		state, err := controller.InspectStore(spaceenv.Current().DiskMount)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(state)
	case "validate-grants":
		var mounts []spaceconfig.Mount
		if err := decodeBoundedJSON(os.Stdin, &mounts, controller.MaxDocument); err != nil {
			return err
		}
		catalogs, _, cleanup, err := controller.CatalogSnapshot(spaceenv.Current().CatalogDir, spaceenv.RunRoot)
		if err != nil {
			return err
		}
		defer cleanup()
		catalogsnapshot.Use(catalogs)
		return validateControllerGrants(mounts)
	case "stop-workloads":
		req, err := readStopWorkloadsRequest(os.Stdin)
		if err != nil {
			return err
		}
		var steps *prettylog.Logger
		if req.Progress {
			// Standard output then carries only the stop steps; whatever else
			// writes there (the container engine, for one) goes nowhere, as
			// before.
			records, err := stopWorkloadRecords()
			if err != nil {
				return err
			}
			defer func() { _ = records.Close() }()
			steps = prettylog.New(records, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
		}
		native := spaceenv.Current()
		space := native.Space
		// The space is closed, but a box stop or the operation the drain waits
		// for can still run beside this helper. The optional report fold
		// requires the native space guard before acquiring box locks.
		return req.run(ctx, space, func(ctx context.Context) (context.Context, func()) {
			unlock, err := spacelock.TryAcquire(ctx, space, true)
			if err != nil {
				return ctx, func() {}
			}
			held := context.WithValue(ctx, spaceHeldKey{}, func() bool { return true })
			catalogs, _, cleanup, err := controller.CatalogSnapshot(native.CatalogDir, spaceenv.RunRoot)
			if err != nil {
				return held, unlock
			}
			catalogsnapshot.Use(catalogs)
			return held, func() { cleanup(); unlock() }
		}, os.Stderr, steps)
	case "initialize":
		var bundle controller.StoreBundle
		if err := decodeBoundedJSON(os.Stdin, &bundle, 64<<20); err != nil {
			return err
		}
		c := spaceenv.Current()
		boot := &spaceconfig.Bootstrap{Name: c.Space, DiskID: c.DiskID, DiskUUID: c.DiskUUID}
		for _, m := range c.Mounts {
			boot.Mounts = append(boot.Mounts, spaceconfig.Mount{Source: m.Source, Writable: m.Writable})
		}
		digest, err := controller.PublishStore(c.DiskMount, boot, bundle)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, digest)
		return err
	case "activate":
		if err := controller.VerifyStoreDirectories(spaceenv.Current().DiskMount); err != nil {
			return err
		}
		c := spaceenv.Current()
		if _, err := spaceconfig.Load(c.Space); err != nil {
			return err
		}
		if err := activateNativeStore(ctx, c); err != nil {
			return err
		}
		err := safepath.RemoveFile(filepath.Join(c.DiskMount, ".controller"), "maintenance")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	case "serve":
		return serveController(ctx)
	case "verify":
		return runControllerVerifier(ctx)
	case "audit-collect":
		return collectNativeAudit(ctx)
	case "collect-storage":
		return collectControllerStorage(ctx)
	case "observe-codex":
		return collectCodexObservation(ctx)
	case "fold-reports":
		return foldControllerReports(ctx)
	default:
		return errors.New("unknown controller infrastructure action")
	}
}

// Only the fixed root service start repairs the account-state bind after a
// guest reboot. Other actions verify it; worker intake keeps its own early
// descriptor claims and verify-only loader above.
func loadControllerActionRuntime(ctx context.Context, action string, verify, prepare func(context.Context) error) error {
	if action == "serve" {
		return prepare(ctx)
	}
	return verify(ctx)
}

func decodeBoundedJSON(r io.Reader, dst any, limit int64) error {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit {
		return errors.New("controller document exceeds size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("trailing controller document data")
	}
	return nil
}

func connectController(ctx context.Context) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(spaceenv.RunRoot, "admin.sock"))
	if err != nil {
		return fmt.Errorf("connect to space controller: %w", err)
	}
	defer func() { _ = conn.Close() }()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if c, ok := conn.(*net.UnixConn); ok {
			_ = c.CloseWrite()
		}
	}()
	_, err = io.Copy(os.Stdout, conn)
	return err
}

func serveController(ctx context.Context) (result error) {
	fileLog := logging.InitFile(os.Stderr)
	defer func() { _ = fileLog.Close() }()
	log := fileLog.Slog().With(prettylog.Actor(logging.Controller))
	// After the launch capture (which precedes descriptor allocation) and
	// before any worker starts.
	raiseControllerFileLimit()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := spaceenv.Current()
	if err := controller.VerifyStoreDirectories(c.DiskMount); err != nil {
		return err
	}
	if _, err := spaceconfig.Load(c.Space); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(spaceenv.RunRoot), 0o755); err != nil {
		return err
	}
	if _, err := controller.PrivateDir(filepath.Dir(spaceenv.RunRoot), filepath.Base(spaceenv.RunRoot)); err != nil {
		return err
	}
	fd, err := unix.Open(filepath.Join(spaceenv.RunRoot, "service.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("another space controller already owns this VM")
	}
	meta, err := controller.PrivateDir(c.DiskMount, ".controller")
	if err != nil {
		return err
	}
	activationObservation, err := readOriginalControllerActivation(meta)
	if err != nil {
		return errors.New("space configuration is not activated")
	}
	if activationObservation != nil {
		defer func() { _ = activationObservation.Close() }()
	}
	// Everything above is store authority: an invalid disk, store or
	// activation refuses to serve. Receipt and recovery metadata below are
	// repairable: their failure starts a read-only server that retries them.
	verifyStorage := func(ctx context.Context) error {
		if err := controller.VerifyRuntimeStorage(ctx); err != nil {
			return &controller.NativeStorageUnavailable{Cause: err}
		}
		if err := controller.VerifyStoreDirectories(c.DiskMount); err != nil {
			return &controller.NativeStorageUnavailable{Cause: err}
		}
		return nil
	}
	recoveryKey, err := controller.LoadRecoveryKey(meta)
	if err != nil {
		return err
	}
	systemPoster := &chatSystemPoster{space: c.Space, log: logging.L()}
	server := &controller.Server{
		Hello:      controller.Hello{Protocol: controller.ProtocolVersion, Bundle: c.Bundle, Space: c.Space, Generation: c.Generation},
		Operations: controllerOperations, Execute: controller.RunWorker,
		StorageWarning: func() string { return diskReserveWarning(c.Space) },
		PostChatSystem: systemPoster.post,
		Receipts:       controller.Receipts{Dir: filepath.Join(meta, "receipts")},
		Maintenance:    func() error { return safepath.WriteFile(meta, "maintenance", []byte(c.Generation), 0o600) },
		ResumeAdmission: func() error {
			err := safepath.RemoveFile(meta, "maintenance")
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		},
		CheckPrincipal: checkOperatorPrincipal,
		ExecTarget:     checkExecTarget,
		ExecSpoolDir:   meta,
		DiskID:         c.DiskID,
		RecoveryKey:    recoveryKey,
		Observe: func(ctx context.Context, r controller.Receipt) ([]controller.BoxObservation, error) {
			return controller.RunBoxObserver(ctx, c.Space, r)
		},
		Verify: func(ctx context.Context, r controller.Receipt) ([]controller.DocumentIntent, error) {
			return controller.RunVerifier(ctx, c.Space, r)
		},
		VerifyStorage: verifyStorage,
	}
	// Optional retained source preparation is separate from server publication.
	// This NEW source lease owns only observer FDs; singleton/source keep their
	// original lexical owners. Its extra qualification error preserves startup.
	sourceLease, sourceLeaseErr := captureControllerServiceSource(ctx, c, fd, activationObservation)
	_ = sourceLeaseErr // explicit source unavailable; no authority fallback
	if sourceLease != nil {
		defer func() { _ = sourceLease.Close() }()
	}
	// Server.PIDAnchor intentionally remains UNSET in this preparation hunk.
	var imageStopMu sync.Mutex
	var stopImages func()
	defer func() {
		imageStopMu.Lock()
		defer imageStopMu.Unlock()
		if stopImages != nil {
			stopImages()
		}
	}()
	serviceCtx := ctx
	defer startControllerTriggers(serviceCtx, server)()
	prepareRecovery := func(ctx context.Context) error {
		if err := verifyStorage(ctx); err != nil {
			return err
		}
		if _, err := controller.PrivateDir(meta, "receipts"); err != nil {
			return err
		}
		// Old workers are already gone (guest supervisor cgroup cleanup), and no
		// new mutations may already be live on a deferred pass. RecoverReceipts
		// excludes their full admission identities. Nothing is replayed.
		interrupted, err := server.RecoverReceipts()
		if err != nil {
			return err
		}
		if interrupted {
			log.Warn("Interrupted operations are closed; current observations are recorded separately and nothing is replayed.")
		}

		imageStopMu.Lock()
		if stopImages == nil {
			stopImages, err = startControllerImages(serviceCtx, ctx, server)
		}
		imageStopMu.Unlock()
		if err != nil {
			return err
		}
		return server.ActivateRecovery(recoveryKey)
	}
	if err := prepareRecovery(ctx); err != nil {
		log.Warn("Controller is recording operations in memory until receipt storage recovers", prettylog.Err(err))
		server.Degrade(err, prepareRecovery)
		// Starting the image manager needs actual backend authority, not receipt
		// history. Do not sweep old names while recovery facts are unavailable.
		imageStopMu.Lock()
		if stopImages == nil {
			var imageErr error
			stopImages, imageErr = startControllerImages(serviceCtx, ctx, server, false)
			if imageErr != nil {
				imageStopMu.Unlock()
				return fmt.Errorf("start controller image service: %w", imageErr)
			}
		}
		imageStopMu.Unlock()
	}
	go server.RunRecovery(ctx)
	if err := installOperatorHelper(); err != nil {
		return err
	}
	if err := publishBoxSkills(boxskills.Root); err != nil {
		return fmt.Errorf("publish box skills: %w", err)
	}
	if err := restoreOperatorEndpoints(ctx); err != nil {
		return err
	}
	if _, err := safepath.ReadFile(meta, "maintenance", 4096); err == nil {
		if err := server.Drain(ctx); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	server.StartChatActivity(ctx, func(failure controller.ChatActivityFailure) (chatpublish.SystemPost, error) {
		return resolveChatActivity(c.Space, failure)
	})
	stopAuditRetention := startAuditRetention(ctx, server)
	defer stopAuditRetention()
	stopStorageGC := startControllerStorageGC(ctx, server)
	defer stopStorageGC()
	stopCodexObserve := startControllerCodexObserve(ctx, server)
	defer stopCodexObserve()
	stopReportFold := startControllerReportFold(ctx, server)
	defer stopReportFold()
	stopAgyCapture := startControllerAgyCapture(ctx, server, meta)
	defer stopAgyCapture()
	operatorDone := make(chan error, 1)
	go func() { operatorDone <- serveOperatorEndpoints(ctx, server); cancel() }()
	defer func() {
		cancel()
		if err := <-operatorDone; err != nil {
			result = err
		}
	}()
	listener, err := controller.Listen(filepath.Join(spaceenv.RunRoot, "admin.sock"), 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	go func() { <-ctx.Done(); _ = listener.Close() }()
	var clients sync.WaitGroup
	defer func() { cancel(); clients.Wait() }()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		clients.Add(1)
		go func() {
			defer clients.Done()
			server.ServeConn(ctx, conn, controller.Principal{})
		}()
	}
}

func runControllerWorker(ctx context.Context) error {
	early, err := acquireEarlyControllerWorker(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = early.Close() }() // optional errors cannot rewrite ordinary result
	work := early.work
	workerProcess = true
	var workerLog *prettylog.Logger
	if logFile := early.Log(); logFile != nil {
		// Shared command code logs through the process Logger; in a worker it
		// writes framed records that the controller relays to the host.
		verbosity, _ := controller.LogVerbosity(work.Request.Log)
		workerLog = logging.InitWorker(logFile, verbosity)
		defer func() { _ = workerLog.Close() }()
	}
	reportTriggerRefusal := func(err error) {
		if refusal, ok := triggerWorkerRefusal(work.Principal, err); workerLog != nil && ok {
			workerLog.Outcome(prettylog.OutcomeFailed, err.Error(), prettylog.Actor(logging.Box), refusal)
		}
	}
	if err := controller.VerifyStoreDirectories(spaceenv.Current().DiskMount); err != nil {
		return err
	}
	ctx = controller.WithTriggerProof(ctx, work.Trigger)
	if work.Principal.Trigger() {
		if err := checkTriggerWorkerAdmission(ctx, work.Principal, work.Request); err != nil {
			reportTriggerRefusal(err)
			return err
		}
	}
	if err := controller.Authorize(work.Principal, work.Request, spaceenv.Current().Space, controllerOperations); err != nil {
		return err
	}
	if err := admitPresentedRequest(work.Request, spaceenv.Current().DiskID); err != nil {
		return err
	}
	warnControllerDisk(work.Request)
	// Retain optional opaque observation through Finish/actual worker return.
	// No SDK accessor or Server.PIDAnchor assignment is installed by this value.
	ctx = context.WithValue(ctx, workerLaunchCandidateKey{}, early.launch)
	ctx = withControllerPrincipal(ctx, work.Principal)
	ctx = context.WithValue(ctx, controllerSessionKey{}, work.Request.Session)
	ctx = context.WithValue(ctx, controllerRequestKey{}, work.Request.ID)
	if early.execOutput != nil {
		ctx = context.WithValue(ctx, execOutputKey{}, controller.NewWire(nil, early.execOutput))
	}
	ctx = withPresentedRequest(ctx, work.Request.Present)
	released, err := early.TakeCheckpoint()
	if err != nil {
		return err
	}
	// NewWorkerCheckpoints transfers SAME original File to ONE physical owner.
	// No direct released.Close remains after this transfer.
	checkpoints := controller.NewWorkerCheckpoints(released)
	defer func() { _ = checkpoints.Close() }()
	// Failure leaves optional source unavailable; ordinary operation/results
	// retain their existing path. This does not install Server.PIDAnchor/SDK.
	bindControllerCheckpoint(ctx, early.launch, checkpoints.SharedChannel())
	ctx = spacelock.WithObserver(ctx, func(ctx context.Context, event spacelock.Event) {
		action := "released"
		if event.Held {
			action = "acquired"
		}
		_, _ = checkpoints.Advisory(ctx, controller.AdvisoryNotice{Action: action, Space: event.Space, Exclusive: event.Exclusive, Token: event.Token})
	})
	ctx = context.WithValue(ctx, controllerAdvisoryKey{}, checkpoints.Advisory)
	ctx = context.WithValue(ctx, controllerReleaseKey{}, checkpoints.Release)
	if work.CaptureLifecycle {
		ctx = controller.WithLifecycleRecorder(ctx, controller.LifecycleCapture{
			DiskID: spaceenv.Current().DiskID, Record: checkpoints.RecordLifecycle,
		})
	}
	ctx = modelcatalog.WithAgyPublisher(ctx, func(ctx context.Context, target modelcatalog.AgyInstall) error {
		_, err := checkpoints.Image(ctx, controller.ImageRequest{Action: "agy-install", Agy: &target})
		return err
	})
	state := &imageWarmState{call: checkpoints.Image, entries: map[string]warmImage{}, enabled: warmingPath(strings.ReplaceAll(work.Request.Method, ".", " ")) || work.Request.Method == "box.edit.apply" || strings.HasPrefix(work.Request.Method, "chat.")}
	state.imagesEnabled = work.Request.Method != "box.restart"
	state.probeEnabled = npmProbeMethod(work.Request.Method) && (len(work.Request.Flags["no-autoupdate"]) == 0 || work.Request.Flags["no-autoupdate"][0] != "true")
	operation := controllerOperations[work.Request.Method]
	if operation.OwnedSetup {
		ctx = context.WithValue(ctx, controllerOwnedSetupKey{}, true)
		ctx = boxstate.WithHolderStatsAttempt(ctx, ownedSessionProbeFailSafe)
		ctx = agentbox.WithOwnedStartInventory(ctx)
	}
	if operation.EffectGated {
		checkpoints.Gate()
		ctx = withWorkerNativeIncarnation(ctx, operation, checkpoints)
		ctx = controller.WithEffectGate(ctx, func(ctx context.Context, intent controller.EffectIntent) error {
			if work.Principal.Trigger() {
				if err := checkTriggerEffect(ctx, work.Principal, work.Request); err != nil {
					return err
				}
			}
			if err := checkpoints.BeginEffects(ctx, intent); err != nil {
				return err
			}
			state.applied = true
			return nil
		})
	}
	completion := &workerCompletion{}
	if operation.Mutates {
		ctx = controller.WithEffectRecorder(ctx, checkpoints)
		ctx = context.WithValue(ctx, workerCompletionKey{}, completion)
	}

	state.force = work.Request.Method == "box.reconcile" && len(work.Request.Flags["rebuild"]) > 0 && work.Request.Flags["rebuild"][0] == "true"
	err = runPreparedControllerWorker(ctx, work, state, executeControllerWorker)
	reportTriggerRefusal(err)

	finish := checkpoints.Finish
	if workerEffectsUncertain(err) {
		finish = checkpoints.FinishUncertain
	}
	// The space-operation wrapper records completion before releasing its
	// locks; every other mutation records it once its handler has returned.
	if operation.Mutates && !completion.owned {
		recordWorkerCompletion(ctx, err)
	}
	if finishErr := finish(); finishErr != nil && err == nil {
		return finishErr
	}
	err = finishMissingBoxWorker(workerLog, err)
	if payload, ok := ctx.Value(execOutputKey{}).(*controller.Wire); ok && err != nil {
		controllerInternalStatus(execPayloadWriter{payload, "exec-diagnostic"}, err)
		return execStatusReported{err}
	}
	return err
}

// Direct worker returns bypass the ordinary Cobra outcome renderer. Publish
// a typed failure while the worker's structured log pipe is still open, so the
// client shows it once as the outcome.
func finishMissingBoxWorker(log *prettylog.Logger, err error) error {
	var missing *missingBoxError
	var changed sessionChangedError
	var exact exactSessionChangedError
	var startup *agentSessionStartError
	switch {
	case log == nil:
		return err
	case errors.As(err, &startup):
		log.Outcome(prettylog.OutcomeFailed, "Agent session startup failed",
			append([]slog.Attr{prettylog.Actor(logging.Session), prettylog.Err(err)}, outcomeRemedy(err)...)...)
	case folderRefused(err) && len(outcomeRemedy(err)) > 0:
		log.Outcome(prettylog.OutcomeFailed, "Command failed",
			append([]slog.Attr{prettylog.Actor(logging.Box), prettylog.Err(err)}, outcomeRemedy(err)...)...)
	case errors.As(err, &missing):
		log.Outcome(prettylog.OutcomeFailed, missing.Error(), prettylog.Actor(logging.Box),
			slog.String(prettylog.KeyRemedy, controller.MissingBoxRemedy))
	case errors.As(err, &changed):
		log.Outcome(prettylog.OutcomeFailed, changed.Error(), prettylog.Actor(logging.Box))
	case errors.As(err, &exact):
		log.Outcome(prettylog.OutcomeFailed, exact.Error(), prettylog.Actor(logging.Box),
			slog.String(ExactSessionRefusalKey, "session_changed"))
	default:
		return err
	}
	if log.Err() == nil {
		return &cliRenderedError{err}
	}
	return err
}

// The private output stream already delivered the worker's diagnostic after
// its command bytes. The process exit still carries the original status.
type execStatusReported struct{ error }

func controllerInternalStatus(stderr io.Writer, err error) int {
	var reported execStatusReported
	if errors.As(err, &reported) {
		return classifyError(reported.error)
	}
	var missing *missingBoxError
	var changed sessionChangedError
	var exact exactSessionChangedError
	var rendered *cliRenderedError
	var early *startupExitStatus
	var startup *agentSessionStartError
	typed := folderRefused(err) || errors.As(err, &missing) || errors.As(err, &changed) || errors.As(err, &exact) || errors.As(err, &early) || errors.As(err, &startup)
	if err != nil && (!typed || !errors.As(err, &rendered)) {
		_, _ = fmt.Fprintln(stderr, "Error:", err)
	}
	return classifyError(err)
}

// The component bridge is installed only in this admitted effect-gated worker.
// The callback still passes through the private FD's actual phase/receipt/box
// checks; a context value itself supplies no effect or publication permission.
func withWorkerNativeIncarnation(ctx context.Context, operation controller.Operation, checkpoints *controller.WorkerCheckpoints) context.Context {
	if checkpoints == nil || !operation.Mutates || !operation.EffectGated {
		return ctx
	}
	ctx = operator.WithNativeListenerRetirer(ctx, checkpoints.RetireOperatorListener)
	return operator.WithNativeIncarnationAllocator(ctx, checkpoints.NativeIncarnation)
}

type workerCompletionKey struct{}

// workerCompletion is claimed by the space-operation wrapper, which records
// completion itself (or deliberately withholds it).
type workerCompletion struct{ owned bool }

func claimWorkerCompletion(ctx context.Context) bool {
	c, ok := ctx.Value(workerCompletionKey{}).(*workerCompletion)
	if ok {
		c.owned = true
	}
	return ok
}

// recordWorkerCompletion durably records an execution that returned normally
// with a known result. A canceled execution or uncertain effects record
// nothing; a panic never reaches here. A normal error is a known failed
// result, never relabeled success. A failed record leaves the outcome to
// finalization, so it is reported without changing the command's result.
func recordWorkerCompletion(ctx context.Context, err error) {
	if ctx.Err() != nil || workerEffectsUncertain(err) || preparationPending(err) {
		return
	}
	if recordErr := controller.CompleteEffects(ctx, classifyError(err)); recordErr != nil {
		logging.L().ErrorContext(ctx, "Operation completion was not recorded", prettylog.Actor(logging.Controller), prettylog.Err(recordErr))
	}
}

// Component services cannot import controller (which owns their declarations).
// Only typed trusted Go errors carry this marker; stdout/message text cannot.
func workerEffectsUncertain(err error) bool {
	var controllerError *controller.EffectsUncertain
	var nativeError *agentbox.NativeEffectsUncertain
	return errors.As(err, &controllerError) || errors.As(err, &nativeError) || errors.Is(err, workercheckpoint.ErrUncertain)
}

// completeBeforeUnlock is deferred by a dispatcher right after it takes its
// native lock. Deferred role publication is registered later, so it runs
// first. Completion is recorded from the dispatcher's own returned outcome
// before the lock is released, never after a failed role, membership or
// channel publication that the dispatcher reports through publicationFailed.
// A panic records nothing: the deferred call re-raises it unchanged.
func completeBeforeUnlock(ctx context.Context, result *error, publicationFailed *bool) {
	if p := recover(); p != nil {
		panic(p)
	}
	if claimWorkerCompletion(ctx) && (publicationFailed == nil || !*publicationFailed) {
		recordWorkerCompletion(ctx, *result)
	}
}

func executeControllerWorker(ctx context.Context, work controller.WorkerInput) error {
	beginObservationViewBudget(ctx)
	defer resetObservationViewBudget()
	if work.Request.Method == "account.secret.set" {
		var secret controllerSecret
		if err := decodeBoundedJSON(bytes.NewReader(work.Request.Payload), &secret, 2*controller.MaxDocument); err != nil {
			return err
		}
		if secret.Value == "" || len(secret.Value) > controller.MaxDocument {
			return errors.New("invalid secret payload size")
		}
		ctx = context.WithValue(ctx, controllerSecretKey{}, secret)
	}
	catalogs, digest, cleanup, err := controller.CatalogSnapshot(spaceenv.Current().CatalogDir, spaceenv.RunRoot)
	if err != nil {
		return err
	}
	defer cleanup()
	catalogsnapshot.Use(catalogs)
	if state, ok := ctx.Value(warmKey{}).(*imageWarmState); ok {
		state.snapshot = digest
	}
	ctx, handled, err := prepareTeamBoxWorker(ctx, &work.Request)
	if handled || err != nil {
		return err
	}
	if handled, err := runControllerChatState(ctx, work.Request, os.Stdout); handled {
		return err
	}
	if handled, err := runControllerRunTarget(ctx, work.Request, spaceenv.Current().DiskID, os.Stdout); handled {
		return err
	}
	// All build/pull paths, including document edits, invoke this only after
	// their own native mutation guard is held.
	collector := nativeStorageCollector(work.Request.Space, os.Stderr)
	ctx = container.WithBuildGuard(ctx, func(ctx context.Context, refs []string) error {
		// A build, pull or disposable-image collection writes the shared
		// image domain; the operation's footprint records that first.
		if err := controller.ExpandEffects(ctx, imagesDomain); err != nil {
			return err
		}
		return collector.beforeBuild(ctx, refs, os.Stderr)
	})
	if handled, err := runControllerAudit(ctx, work.Request, os.Stdin, os.Stdout); handled {
		return err
	}
	if handled, err := runControllerStorageSet(ctx, work.Request, os.Stdout); handled {
		return err
	}
	if work.Request.Method == upgradeReviewInventoryMethod {
		return runUpgradeReviewInventory(ctx, work.Request, os.Stdout)
	}
	if work.Request.Method == upgradeStopMethod {
		return runControllerUpgradeStop(ctx, work.Request, os.Stdout, os.Stderr)
	}
	if work.Request.Method == upgradeDeclarationsMethod {
		return runControllerDeclarationUpgrade(ctx, work.Request, os.Stdout, os.Stderr)
	}
	if work.Request.Method == chatMigrateMethod {
		return runControllerChatMigration(ctx, work.Request, os.Stdout, os.Stderr)
	}
	if work.Request.Method == chatDataUpgradeMethod {
		return runControllerChatDataUpgrade(ctx, work.Request, os.Stdout, os.Stderr)
	}
	if handled, err := runControllerChatRuntime(ctx, work.Request, os.Stdout, os.Stderr); handled {
		return err
	}
	if handled, err := runControllerChatChannels(ctx, work.Request, os.Stdout); handled {
		return err
	}
	if handled, err := runControllerChatParticipation(ctx, work.Request, os.Stdout, os.Stderr); handled {
		return err
	}
	if work.Request.Method == "chat.stream" {
		return runControllerChatStream(ctx, work.Request, os.Stdin, os.Stdout, os.Stderr)
	}
	if work.Request.Method == "chat.artifact.upload" {
		return runControllerChatImage(ctx, work.Request, os.Stdin, os.Stdout)
	}
	if work.Request.Method == "box.files.export" {
		return runControllerBoxFiles(ctx, work.Request, os.Stdout, os.Stderr)
	}
	if work.Request.Method == "chat.choice-operators" {
		return runControllerChoiceOperators(ctx, work.Request, os.Stdout)
	}
	if work.Request.Method == "chat.artifact.read" {
		return runControllerChatArtifactRead(ctx, work.Request, os.Stdout)
	}
	if err := translateOperatorRequest(ctx, work.Principal, &work.Request); err != nil {
		return err
	}
	if work.Request.Method == "control.complete" {
		return runControllerCompletion(ctx, work.Principal, work.Request)
	}
	if handled, err := runControllerView(ctx, work.Request, os.Stdout); handled {
		return err
	}
	if handled, err := runControllerDocument(ctx, work.Request, digest); handled {
		return err
	}
	if work.Request.Method == "box.copy" && len(work.Request.Payload) > 0 {
		if !work.Principal.Admin() {
			return errors.New("box operators cannot import a cross-space source")
		}
		source, err := decodeCopySource(work.Request.Payload)
		if err != nil {
			return err
		}
		if len(work.Request.Args) != 2 || source.Name != work.Request.Args[0] {
			return errors.New("copy source identity mismatch")
		}
		ctx = context.WithValue(ctx, copySourceKey{}, source)
	}
	// Force the trusted scope even when the public command's space flag was
	// omitted; a caller's persisted context has no authority inside this VM.
	if work.Request.Flags == nil {
		work.Request.Flags = map[string][]string{}
	}
	work.Request.Flags["space"] = []string{spaceenv.Current().Space}
	root := newRootCmd()
	root.SilenceErrors = true
	argv, err := controllerCommandArgs(root, work.Request)
	if err != nil {
		return err
	}
	root.SetArgs(argv)
	return root.ExecuteContext(ctx)
}

// Encoding flags uses the real shared definitions, preserving slice/array
// semantics, explicit empty values and -- for command arguments.
func controllerFlagArgs(flags *pflag.FlagSet, values map[string][]string) ([]string, error) {
	var argv []string
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		f := flags.Lookup(name)
		if f == nil {
			return nil, fmt.Errorf("unknown command flag %q", name)
		}
		v := values[name]
		if f.Value.Type() == "stringSlice" {
			var encoded bytes.Buffer
			if len(v) > 0 {
				w := csv.NewWriter(&encoded)
				if err := w.Write(v); err != nil {
					return nil, err
				}
				w.Flush()
				if err := w.Error(); err != nil {
					return nil, err
				}
			}
			value := strings.TrimSuffix(encoded.String(), "\n")
			if name == "agent-extra-args" {
				// A zero-field list clears inheritance. Go's CSV writer also
				// emits an empty line for one empty operand, so quote it.
				if len(v) == 1 && v[0] == "" {
					value = "\"\""
				}
				// A CSV read normalizes each CRLF to LF, even inside quotes.
				// Protect the CR from this one transport decode.
				value = strings.ReplaceAll(value, "\r\n", "\r\r\n")
			}
			argv = append(argv, "--"+name+"="+value)
		} else {
			for _, value := range v {
				argv = append(argv, "--"+name+"="+value)
			}
		}
	}
	return argv, nil
}

func controllerCommandArgs(root *cobra.Command, req controller.Request) ([]string, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	beforeDash := len(req.Args)
	if req.Dash >= 0 {
		beforeDash = req.Dash
	}
	for _, arg := range req.Args[:beforeDash] {
		if strings.HasPrefix(arg, "-") {
			return nil, errors.New("controller positional arguments cannot inject command flags")
		}
	}
	words := strings.Split(req.Method, ".")
	if req.Method == templatePreviewMethod {
		// The separate read operation must never reach the mutation path,
		// including when an operator constructs the request directly.
		words = []string{"box", "create"}
		if !slices.Equal(req.Flags["preview"], []string{"true"}) {
			return nil, errors.New("template preview requires --preview")
		}
	}
	cmd, remaining, err := root.Find(words)
	if err != nil || len(remaining) != 0 || strings.TrimPrefix(cmd.CommandPath(), root.Name()+" ") != strings.Join(words, " ") {
		return nil, errors.New("controller method has no shared command")
	}
	if cmd.RunE == nil {
		return nil, errors.New("controller method is not executable")
	}
	flags := pflag.NewFlagSet("operation", pflag.ContinueOnError)
	flags.AddFlagSet(cmd.Flags())
	flags.AddFlagSet(cmd.InheritedFlags())
	flagArgs, err := controllerFlagArgs(flags, req.Flags)
	if err != nil {
		return nil, err
	}
	argv := append(append([]string{}, words...), flagArgs...)
	if req.Dash < 0 {
		return append(argv, req.Args...), nil
	}
	argv = append(argv, req.Args[:req.Dash]...)
	argv = append(argv, "--")
	return append(argv, req.Args[req.Dash:]...), nil
}
