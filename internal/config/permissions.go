//go:build !windows

package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/steveyegge/beads/internal/remedy"
)

const (
	// BeadsDirPerm is the permission mode for .beads/ directories (owner-only).
	BeadsDirPerm fs.FileMode = 0700
	// BeadsFilePerm is the permission mode for state files inside .beads/ (owner-only).
	BeadsFilePerm fs.FileMode = 0600
)

// EnsureBeadsDir creates the .beads directory with secure permissions.
func EnsureBeadsDir(path string) error {
	return os.MkdirAll(path, BeadsDirPerm)
}

// CheckBeadsDirPermissions warns to stderr if the .beads directory has
// group or world-accessible permissions. The check is non-fatal.
func CheckBeadsDirPermissions(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return // directory doesn't exist yet
	}
	perm := info.Mode().Perm()
	if perm&0077 != 0 {
		// The path is named and passed to chmod through the remedy printer:
		// one shell word, and a <path> placeholder when no quoting passes it
		// on unchanged (internal/remedy).
		arg, note := remedy.CommandArg(runtime.GOOS, path, "<path>")
		fmt.Fprintf(os.Stderr, "Warning: %s has permissions %04o (recommended: 0700). Run: chmod 700 %s%s\n", remedy.PrintedValue(path), perm, arg, note)
	}
}

// RepairBeadsDirPermissions is the per-command startup check. When the .beads
// directory has group or world-accessible bits it sets it to BeadsDirPerm and
// says so once on stderr. A git checkout creates a tracked .beads/ by umask
// (0755), so without the repair every command in every worktree and fresh
// clone of such a repo warned (bd-6egf, GH#3981). When the repair is refused
// (not the owner, a symlink, a read-only filesystem) it warns as
// CheckBeadsDirPermissions does. Only a directory named .beads is repaired:
// an explicit --db or BEADS_DB file with no .beads above it resolves to the
// file's parent, which can be any directory (the home directory included),
// so anything else keeps the warning.
func RepairBeadsDirPermissions(path string) {
	if filepath.Base(path) != ".beads" {
		CheckBeadsDirPermissions(path)
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return // directory doesn't exist yet
	}
	before := info.Mode().Perm()
	if before&0077 == 0 {
		return
	}
	if fixed, err := FixBeadsDirPermissions(path); err != nil || !fixed {
		CheckBeadsDirPermissions(path)
		return
	}
	fmt.Fprintf(os.Stderr, "Fixed %s permissions: %04o -> %04o (owner-only)\n", remedy.PrintedValue(path), before, BeadsDirPerm)
}

// FixBeadsDirPermissions sets the .beads directory to BeadsDirPerm when it
// has group or world-accessible bits. Returns true if permissions changed.
func FixBeadsDirPermissions(path string) (bool, error) {
	return fixBeadsDirPermissions(path, openBeadsDirHandle)
}

type beadsDirHandle interface {
	Stat() (os.FileInfo, error)
	Chmod(os.FileMode) error
	Close() error
}

func fixBeadsDirPermissions(path string, openDir func(string) (beadsDirHandle, error)) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil // directory doesn't exist yet
		}
		return false, fmt.Errorf("failed to inspect %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("refusing to chmod %s: path is a symbolic link", path)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("refusing to chmod %s: path is not a directory", path)
	}
	perm := info.Mode().Perm()
	if perm&0077 == 0 {
		return false, nil // no group or world-accessible bits
	}

	dir, err := openDir(path)
	if err != nil {
		return false, fmt.Errorf("failed to open %s securely: %w", path, err)
	}
	defer func() { _ = dir.Close() }()

	openedInfo, err := dir.Stat()
	if err != nil {
		return false, fmt.Errorf("failed to inspect opened directory %s: %w", path, err)
	}
	if !openedInfo.IsDir() || !os.SameFile(info, openedInfo) {
		return false, fmt.Errorf("refusing to chmod %s: path changed during permission repair", path)
	}
	if err := dir.Chmod(BeadsDirPerm); err != nil {
		return false, fmt.Errorf("failed to chmod %s to %04o: %w", path, BeadsDirPerm, err)
	}
	// A filesystem can accept chmod and keep the old mode (WSL's /mnt/c
	// without the metadata mount option), so read the mode back.
	afterInfo, err := dir.Stat()
	if err != nil {
		return false, fmt.Errorf("failed to inspect %s after chmod: %w", path, err)
	}
	if after := afterInfo.Mode().Perm(); after&0077 != 0 {
		return false, fmt.Errorf("chmod %s to %04o did not take effect: mode is still %04o", path, BeadsDirPerm, after)
	}
	return true, nil
}
