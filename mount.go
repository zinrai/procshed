package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Device files to bind mount from host into the container.
var bindDevices = []string{
	"/dev/null",
	"/dev/zero",
	"/dev/random",
	"/dev/urandom",
	"/dev/tty",
}

// Symlinks made in the container's /dev, by name.
var devLinks = map[string]string{
	"ptmx":   "pts/ptmx",
	"fd":     "/proc/self/fd",
	"stdin":  "/proc/self/fd/0",
	"stdout": "/proc/self/fd/1",
	"stderr": "/proc/self/fd/2",
}

// SetupMounts prepares /proc, /dev, /sys inside the new rootfs.
// This is called from the child process inside the new mount namespace,
// before pivot_root.
func SetupMounts(rootfs string) error {
	if err := setupDev(rootfs); err != nil {
		return fmt.Errorf("setting up /dev: %w", err)
	}

	if err := setupProc(rootfs); err != nil {
		return fmt.Errorf("setting up /proc: %w", err)
	}

	if err := setupSys(rootfs); err != nil {
		return fmt.Errorf("setting up /sys: %w", err)
	}

	return nil
}

func setupDev(rootfs string) error {
	devDir := filepath.Join(rootfs, "dev")
	if err := os.MkdirAll(devDir, 0755); err != nil {
		return err
	}

	// A tmpfs over the rootfs's own /dev, not binding onto the nodes the
	// template holds: those are then neither opened, which for a tty node
	// fails with ENXIO without a controlling terminal, nor reachable from
	// the container, and nothing written to /dev stays in the rootfs.
	if err := syscall.Mount("tmpfs", devDir, "tmpfs", syscall.MS_NOSUID, "mode=755"); err != nil {
		return fmt.Errorf("mounting tmpfs: %w", err)
	}

	// Bind mount individual device files
	for _, dev := range bindDevices {
		target := filepath.Join(rootfs, dev)
		if err := os.WriteFile(target, nil, 0644); err != nil {
			return fmt.Errorf("creating %s: %w", target, err)
		}
		if err := syscall.Mount(dev, target, "", syscall.MS_BIND, ""); err != nil {
			return fmt.Errorf("bind mount %s: %w", dev, err)
		}
	}

	// Mount devpts for pseudo-terminals
	ptsDir := filepath.Join(devDir, "pts")
	if err := os.Mkdir(ptsDir, 0755); err != nil {
		return err
	}
	if err := syscall.Mount("devpts", ptsDir, "devpts", 0, "newinstance,ptmxmode=0666"); err != nil {
		return fmt.Errorf("mounting devpts: %w", err)
	}

	// Container-private POSIX shared memory
	shmDir := filepath.Join(devDir, "shm")
	if err := os.Mkdir(shmDir, 0755); err != nil {
		return err
	}
	if err := syscall.Mount("tmpfs", shmDir, "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, "mode=1777"); err != nil {
		return fmt.Errorf("mounting /dev/shm: %w", err)
	}

	// The symlinks a /dev is expected to hold, which the tmpfs hides with
	// the rest of the template's /dev
	for name, target := range devLinks {
		if err := os.Symlink(target, filepath.Join(devDir, name)); err != nil {
			return fmt.Errorf("symlink %s: %w", name, err)
		}
	}

	return nil
}

func setupProc(rootfs string) error {
	procDir := filepath.Join(rootfs, "proc")
	if err := os.MkdirAll(procDir, 0755); err != nil {
		return err
	}

	// Mount a new /proc for the PID namespace
	if err := syscall.Mount("proc", procDir, "proc", 0, ""); err != nil {
		return fmt.Errorf("mounting /proc: %w", err)
	}

	return nil
}

func setupSys(rootfs string) error {
	sysDir := filepath.Join(rootfs, "sys")
	if err := os.MkdirAll(sysDir, 0755); err != nil {
		return err
	}

	// Bind mount /sys as read-only
	if err := syscall.Mount("/sys", sysDir, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		return fmt.Errorf("bind mount /sys: %w", err)
	}

	// Remount as read-only
	if err := syscall.Mount("", sysDir, "", syscall.MS_BIND|syscall.MS_REMOUNT|syscall.MS_RDONLY|syscall.MS_REC, ""); err != nil {
		return fmt.Errorf("remount /sys read-only: %w", err)
	}

	return nil
}
