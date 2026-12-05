//go:build !windows

package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// captureRepairStderr returns what RepairBeadsDirPermissions(dir) writes to
// stderr.
func captureRepairStderr(t *testing.T, dir string) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	RepairBeadsDirPermissions(dir)
	_ = w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

func permOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// TestRepairBeadsDirPermissions_FixesOnceWithNotice pins bd-6egf (upstream
// GH#3981): a git checkout creates a tracked .beads/ by umask (0755), so the
// per-command check repairs it to 0700 and says so once, instead of warning
// on every command in every worktree and fresh clone.
func TestRepairBeadsDirPermissions_FixesOnceWithNotice(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".beads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	got := captureRepairStderr(t, dir)
	want := fmt.Sprintf("Fixed %s permissions: 0755 -> 0700 (owner-only)\n", dir)
	if got != want {
		t.Errorf("first run stderr = %q, want %q", got, want)
	}
	if perm := permOf(t, dir); perm != BeadsDirPerm {
		t.Errorf("perm after repair = %04o, want %04o", perm, BeadsDirPerm)
	}

	if again := captureRepairStderr(t, dir); again != "" {
		t.Errorf("second run stderr = %q, want nothing once repaired", again)
	}
}

func TestRepairBeadsDirPermissions_SecureIsSilent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".beads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := captureRepairStderr(t, dir); got != "" {
		t.Errorf("stderr = %q, want nothing for a 0700 dir", got)
	}
	if perm := permOf(t, dir); perm != 0o700 {
		t.Errorf("perm = %04o, want 0700", perm)
	}
}

func TestRepairBeadsDirPermissions_NonexistentIsSilent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".beads")
	if got := captureRepairStderr(t, dir); got != "" {
		t.Errorf("stderr = %q, want nothing for a missing dir", got)
	}
}

// TestRepairBeadsDirPermissions_WarnsWhenRepairRefused keeps the old warning
// for a .beads the repair will not chmod: here a symlink, which
// FixBeadsDirPermissions refuses. The target keeps its mode.
func TestRepairBeadsDirPermissions_WarnsWhenRepairRefused(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "real-beads")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, ".beads")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	got := captureRepairStderr(t, link)
	want := fmt.Sprintf("Warning: %s has permissions 0755 (recommended: 0700). Run: chmod 700 %s\n", link, link)
	if got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	if perm := permOf(t, target); perm != 0o755 {
		t.Errorf("symlink target perm = %04o, want it left at 0755", perm)
	}
}

// TestRepairBeadsDirPermissions_WarnsForNonBeadsDir keeps the old warning,
// and the mode, for a beads dir not named .beads: an explicit --db or
// BEADS_DB file with no .beads above it resolves to the file's parent, such
// as the home directory, which the per-command repair must not chmod.
func TestRepairBeadsDirPermissions_WarnsForNonBeadsDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "workdir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	got := captureRepairStderr(t, dir)
	want := fmt.Sprintf("Warning: %s has permissions 0755 (recommended: 0700). Run: chmod 700 %s\n", dir, dir)
	if got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	if perm := permOf(t, dir); perm != 0o755 {
		t.Errorf("perm = %04o, want it left at 0755", perm)
	}
}
