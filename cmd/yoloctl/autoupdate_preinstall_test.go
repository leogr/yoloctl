package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/container"
)

func TestAutoupdateCancelDuringPreinstallInspection(t *testing.T) {
	const start = "2026-11-14T10:00:00.1Z"
	raw := `[{"Id":"` + expectedRunID + `","Name":"coder","Config":{"Labels":{}},"State":{"Status":"running","Running":true,"Pid":42,"StartedAt":"` + start + `"}}]`
	c, _ := maintenanceTargetFixture(t, raw)
	d := os.Getenv("YOLOCTL_TEST_MAINTENANCE_DIR")
	socket := filepath.Join(shortSocketDir(t), "wait.sock")
	t.Setenv("YOLOCTL_TEST_PREINSTALL_SOCKET", socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	script := `#!/usr/bin/env python3
import os, pathlib, socket, sys
d=pathlib.Path(os.environ["YOLOCTL_TEST_MAINTENANCE_DIR"])
a=sys.argv[sys.argv.index("--")+1:]
if a[2]=="inspect":
 if (d/"read-version").exists():
  with socket.socket(socket.AF_UNIX) as s:
   s.connect(os.environ["YOLOCTL_TEST_PREINSTALL_SOCKET"])
   s.recv(1)
 print((d/"inspect.json").read_text())
elif a[2]=="exec" and len(a)>8 and a[8]=="cat":
 (d/"read-version").touch()
 print('{"version":"1.2.3"}')
else:
 (d/"unexpected-operation").touch()
 sys.exit(97)
`
	if err := os.WriteFile(filepath.Join(d, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(container.WithExpectedRuns(t.Context()), 2*time.Minute)
	defer cancel()
	container.ExpectedRunsFrom(ctx).Expect("coder", container.Run{ID: expectedRunID, StartedAt: start, PID: 42})
	done := make(chan error, 1)
	seen := make(chan net.Conn, 1)
	go func() { conn, _ := l.Accept(); seen <- conn }()
	var updated bool
	go func() {
		done <- updateAgentInRun(ctx, c, "coder", &agentprofile.Profile{NpmPackage: "@vendor/agent"}, "1.2.4", &updated)
	}()
	select {
	case conn := <-seen:
		if conn == nil {
			t.Fatal("no connection from pre-install inspection")
		}
		defer func() { _ = conn.Close() }()
	case err := <-done:
		t.Fatalf("ended before second inspection: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || updated {
		t.Fatalf("pre-install inspection canceled: %v, updated=%t", err, updated)
	}
	if _, err := os.Stat(filepath.Join(d, "unexpected-operation")); !os.IsNotExist(err) {
		t.Fatal("unexpected operation ran")
	}
}
