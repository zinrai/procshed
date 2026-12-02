package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// InitConfig is passed from the parent process via environment variable.
type InitConfig struct {
	Rootfs   string `json:"rootfs"`
	Hostname string `json:"hostname"`
}

// cmdInit is the entry point for the child process after clone.
// It runs inside the new namespaces and performs:
//   - make-rprivate
//   - mount /proc, /dev, /sys
//   - pivot_root
//   - set hostname
//   - reap adopted processes as PID 1
func cmdInit() {
	data := os.Getenv("PROCSHED_INIT")
	if data == "" {
		slog.Error("PROCSHED_INIT not set")
		os.Exit(1)
	}

	var cfg InitConfig
	if err := json.Unmarshal([]byte(data), &cfg); err != nil {
		slog.Error("parsing init config", "error", err)
		os.Exit(1)
	}

	if err := nsInit(&cfg); err != nil {
		slog.Error("init failed", "error", err)
		os.Exit(1)
	}

	reapForever()
}

// reapForever does the job of PID 1: it never exits and reaps the processes
// it adopts. It never returns.
func reapForever() {
	// Not left to the Go runtime: its default action for a signal ends the
	// process, and the container ends with PID 1
	signals := make(chan os.Signal, 1)
	signal.Notify(signals)

	for sig := range signals {
		if sig == syscall.SIGCHLD {
			reapChildren()
		}
	}
}

// reapChildren reaps every child that has exited.
func reapChildren() {
	// Not one Wait4 per SIGCHLD: signals coalesce, so one SIGCHLD may stand
	// for several exits
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if pid <= 0 || err != nil {
			return
		}
	}
}

func nsInit(cfg *InitConfig) error {
	// Prevent mount propagation to host
	if err := syscall.Mount("", "/", "", syscall.MS_PRIVATE|syscall.MS_REC, ""); err != nil {
		return fmt.Errorf("make-rprivate: %w", err)
	}

	// Setup mounts inside the new rootfs
	if err := SetupMounts(cfg.Rootfs); err != nil {
		return fmt.Errorf("setup mounts: %w", err)
	}

	// pivot_root to the new rootfs
	if err := pivotRoot(cfg.Rootfs); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}

	// Set hostname
	if err := syscall.Sethostname([]byte(cfg.Hostname)); err != nil {
		return fmt.Errorf("sethostname: %w", err)
	}

	return nil
}

func pivotRoot(newRoot string) error {
	// pivot_root requires the new root and the old root to be
	// on different mount points. Bind mount the new root onto itself.
	if err := syscall.Mount(newRoot, newRoot, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		return fmt.Errorf("bind mount new root: %w", err)
	}

	// Create directory for old root
	oldRoot := filepath.Join(newRoot, ".pivot_old")
	if err := os.MkdirAll(oldRoot, 0700); err != nil {
		return fmt.Errorf("mkdir old root: %w", err)
	}

	// pivot_root
	if err := syscall.PivotRoot(newRoot, oldRoot); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}

	// Change to new root
	if err := os.Chdir("/"); err != nil {
		return fmt.Errorf("chdir: %w", err)
	}

	// Unmount old root
	if err := syscall.Unmount("/.pivot_old", syscall.MNT_DETACH); err != nil {
		return fmt.Errorf("unmount old root: %w", err)
	}

	// Remove old root mount point
	os.Remove("/.pivot_old")

	return nil
}
