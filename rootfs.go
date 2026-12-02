package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
)

const containersDir = "/var/local/procshed/containers"

func containerDir(name string) string {
	return filepath.Join(containersDir, name)
}

func rootfsDir(name string) string {
	return filepath.Join(containerDir(name), "rootfs")
}

func rootfsExists(name string) bool {
	_, err := os.Stat(rootfsDir(name))
	return err == nil
}

// RootfsCreate copies the template rootfs into the container's own rootfs.
// An existing rootfs is kept as it is.
func RootfsCreate(name, template string) error {
	if rootfsExists(name) {
		slog.Info("rootfs already exists", "name", name)
		return nil
	}

	dst := rootfsDir(name)
	tmp := dst + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return fmt.Errorf("removing %s: %w", tmp, err)
	}
	if err := os.MkdirAll(containerDir(name), 0755); err != nil {
		return fmt.Errorf("creating %s: %w", containerDir(name), err)
	}

	slog.Info("copying rootfs", "name", name, "from", template)
	// Not a copy in Go: cp -a already preserves hard links, device nodes,
	// xattrs (file capabilities) and ACLs, and --reflink shares blocks on CoW filesystems
	out, err := exec.Command("cp", "-a", "--reflink=auto", "--", template, tmp).CombinedOutput()
	if err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("copying %s: %w: %s", template, err, out)
	}

	// Not copied to dst directly: an interrupted copy would be taken for a complete rootfs
	if err := os.Rename(tmp, dst); err != nil {
		return fmt.Errorf("renaming %s: %w", tmp, err)
	}
	return nil
}

// RootfsDelete removes the container's rootfs.
func RootfsDelete(name string) error {
	return os.RemoveAll(containerDir(name))
}
