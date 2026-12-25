package server

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/apps/server/internal/persist"
)

func TestDeployRejectsBusyPanelBeforeReadiness(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	config := runConfig(t, true)
	config.Network.PanelAddress = busy.Addr().String()
	dir := t.TempDir()
	config.Files.ReadyFile = filepath.Join(dir, "ready")
	config.Files.ActivateFile = filepath.Join(dir, "activate")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := Run(ctx, config); err == nil || !strings.Contains(err.Error(), "network panel") {
		t.Errorf("expected a panel bind error, got %v", err)
	}
	for _, path := range []string{config.Files.ReadyFile, config.DatabasePath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected file %s before panel bind: %v", path, err)
		}
	}
}

func pendingActivation(t *testing.T) (string, string, <-chan error) {
	t.Helper()
	dir := t.TempDir()
	store, err := persist.Open(filepath.Join(dir, "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	ready, activate := filepath.Join(dir, "ready"), filepath.Join(dir, "activate")
	go func() { done <- waitDeployActivation(ctx, store, ready, activate); close(done) }()
	t.Cleanup(func() {
		cancel()
		for range done {
		}
		store.Close()
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		if data, readErr := os.ReadFile(ready); readErr == nil && strings.TrimSpace(string(data)) == strconv.Itoa(os.Getpid())+" ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("readiness file was not created")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatal("server did not wait for activation", err)
	default:
	}
	return ready, activate, done
}

func TestDeployWaitsForMatchingPIDBeforeActivation(t *testing.T) {
	ready, activate, done := pendingActivation(t)
	pid := strconv.Itoa(os.Getpid())
	data, err := os.ReadFile(ready)
	if err != nil || strings.TrimSpace(string(data)) != pid+" ready" {
		t.Fatal("invalid readiness", err)
	}
	if err = os.WriteFile(activate, []byte(pid), 0600); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(ready)
	if err != nil || strings.TrimSpace(string(data)) != pid+" active" {
		t.Fatal("activation not acknowledged", err)
	}
}

func TestDeployRejectsActivationForAnotherProcess(t *testing.T) {
	ready, activate, done := pendingActivation(t)
	if err := os.WriteFile(activate, []byte("0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("activation for another PID was accepted")
	}
	data, err := os.ReadFile(ready)
	if err != nil || strings.Contains(string(data), "active") {
		t.Fatal("rejected activation opened admission", err)
	}
}
