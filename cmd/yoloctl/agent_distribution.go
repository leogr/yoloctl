package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/callerhttp"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/nativerelease"
)

var doAgentRegistryRequest = func(req *http.Request) (*http.Response, error) {
	client := &http.Client{Transport: agentRegistryTransport(req.Context(), callerhttp.Dial)}
	return client.Do(req)
}

// agentRegistryTransport is the registry request's transport: its dial and
// TLS setup follow the request's context (callerhttp).
func agentRegistryTransport(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	return callerhttp.Transport(ctx, dial)
}

func fetchAgentLatest(ctx context.Context, p *agentprofile.Profile) (*agentLatestInfo, error) {
	if p.NativeRelease == "" {
		return fetchNpmLatest(ctx, p.NpmPackage)
	}
	r, err := nativerelease.Lookup(p.NativeRelease)
	if err != nil {
		return nil, err
	}
	url, err := r.ManifestURL(runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := doAgentRegistryRequest(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("native manifest: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1024*1024 {
		return nil, fmt.Errorf("native manifest too large")
	}
	// Some upstream responses carry gzip bytes without Content-Encoding.
	if bytes.HasPrefix(raw, []byte{0x1f, 0x8b}) {
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer func() { _ = gz.Close() }()
		raw, err = io.ReadAll(io.LimitReader(gz, 1024*1024+1))
		if err != nil || len(raw) > 1024*1024 {
			return nil, fmt.Errorf("invalid compressed native manifest")
		}
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	if strings.TrimSpace(manifest.Version) == "" || strings.ContainsAny(manifest.Version, "\r\n\x1b") {
		return nil, fmt.Errorf("native manifest has invalid version")
	}
	return &agentLatestInfo{Latest: manifest.Version}, nil
}

func fetchAgentLatestCached(ctx context.Context, p *agentprofile.Profile, ttl time.Duration) (*agentLatestInfo, error) {
	key := p.Distribution()
	if info, ok := readNpmLatestCache(key, ttl, time.Now()); ok {
		return info, nil
	}
	info, err := fetchAgentLatest(ctx, p)
	if err != nil {
		return nil, err
	}
	_ = writeNpmLatestCache(key, info, time.Now())
	return info, nil
}

func fetchInstalledAgentVersion(ctx context.Context, c *container.Client, box string, p *agentprofile.Profile) (string, error) {
	if p.NativeRelease == "" {
		return fetchInstalledNpmVersion(ctx, c, box, p.NpmPackage)
	}
	r, err := nativerelease.Lookup(p.NativeRelease)
	if err != nil {
		return "", err
	}
	return fetchInstalledVersionFile(ctx, c, box, r.MetadataPath())
}

// target selects the container; name is the box name error remedies use.
func installAgentLatest(ctx context.Context, c *container.Client, target, name string, p *agentprofile.Profile) error {
	if p.NativeRelease == "" {
		var err error
		if agentprofile.ModelAdapterFor(p.Adapter) == agentprofile.ModelOpenCode && p.NpmPackage == modelcatalog.OpenCodePackage {
			err = installOpenCodeWithCatalog(ctx, c, target, name)
		} else if agentprofile.ModelAdapterFor(p.Adapter) == agentprofile.ModelPi && p.NpmPackage == agentnpm.PiPackage {
			err = installPiWithCatalog(ctx, c, target, name, p.Name)
		} else if agentprofile.ModelAdapterFor(p.Adapter) == agentprofile.ModelCodex && p.NpmPackage == agentnpm.CodexPackage {
			err = installCodexWithCatalog(ctx, c, target, name)
		} else {
			err = npmInstallGlobalAtLatest(ctx, c, target, name, p.NpmPackage)
		}
		if errors.Is(err, errNpmInstallRunning) {
			return fmt.Errorf("Another update of %s is still running in box %s. Try again when it has finished.", p.Name, name) //nolint:staticcheck // Approved user-facing copy.
		}
		return err
	}
	r, err := nativerelease.Lookup(p.NativeRelease)
	if err != nil {
		return err
	}
	id, err := c.ResolveContainerID(ctx, target)
	if err != nil {
		return err
	}
	ready := false
	details, err := c.Inspect(ctx, id)
	if err == nil {
		ready, err = inspectNativeInstaller(details)
	}
	if cause := ctx.Err(); cause != nil {
		return cause
	}
	if errors.Is(err, agentbox.ErrProgramMountConflict) {
		// A box recreate binds the current set; on a damaged copy it cannot.
		if damage := damagedProgramSetFn(c.Env()); damage != nil {
			return fmt.Errorf("%w: %w. %w", errNativeInstallerAbsent, err, damage)
		}
		return fmt.Errorf("%w: %w. Run yoloctl box recreate %s --space %s to restore this box's program set. Recreation removes files stored only in the container",
			errNativeInstallerAbsent, err, name, c.Env())
	}
	if err != nil {
		// Unknown is not absent: only observed evidence earns the advice to
		// recreate, which costs the files stored only in the container.
		return fmt.Errorf("%w: %w. Nothing was installed. Check the box with yoloctl box inspect %s --space %s, then run the update again",
			errNativeInstallerUnchecked, err, name, c.Env())
	}
	if !ready {
		if damage := damagedProgramSetFn(c.Env()); damage != nil {
			return fmt.Errorf("%w. %w", errNativeInstallerAbsent, damage)
		}
		return fmt.Errorf("%w. Run yoloctl box recreate %s --space %s to update this box's program set. Recreation removes files stored only in the container",
			errNativeInstallerAbsent, name, c.Env())
	}
	agy := verifiedAgyInstall(ctx, c, name, p, details)
	if agy.Box != "" {
		if _, err := callAgySelection(ctx, "agy-install", agy, nil); err != nil {
			return fmt.Errorf("mark the agy installation before update: %w", err)
		}
	}
	if err := c.Shell(ctx, nativeInstallArgs(id, r)...); err != nil {
		return err
	}
	if agy.Box != "" {
		version, err := fetchInstalledVersionFile(ctx, c, id, r.MetadataPath())
		if err == nil {
			agy.Version = version
			var run *container.Run
			if details.Running {
				observed := container.RunOf(details)
				run = &observed
			}
			_, _ = callAgySelection(ctx, "agy-install", agy, run)
		}
	}
	return nil
}

var inspectNativeInstaller = agentbox.NativeReleaseInstallerReady

var (
	errNativeInstallerAbsent    = errors.New("the box's program set has no native release installer")
	errNativeInstallerUnchecked = errors.New("the box's program set could not be checked")
)

func nativeInstallArgs(containerID string, r nativerelease.Release) []string {
	installer := browserbridge.Mount + "/" + browserbridge.NativeReleaseInstallName
	return agentMaintenanceExecArgs(containerID, r.InstallArgs(installer)...)
}
