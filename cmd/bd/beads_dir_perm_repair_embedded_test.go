//go:build cgo && !windows

package main

import (
	"os"
	"strings"
	"testing"
)

// TestEmbeddedBeadsDirPermissionRepair pins bd-6egf (upstream GH#3981): a
// .beads/ that a git checkout left at 0755, as in every worktree and fresh
// clone of a repo that tracks .beads/, is repaired to 0700 by the first bd
// command, which says so once; later commands are silent. Before the fix
// every command warned and nothing changed the mode.
func TestEmbeddedBeadsDirPermissionRepair(t *testing.T) {
	if os.Getenv("BEADS_TEST_EMBEDDED_DOLT") != "1" {
		t.Skip("set BEADS_TEST_EMBEDDED_DOLT=1 to run embedded dolt integration tests")
	}
	t.Parallel()

	bd := buildEmbeddedBD(t)
	dir, beadsDir, _ := bdInit(t, bd, "--prefix", "pr")

	// The mode git gives a checked-out directory under the usual umask.
	if err := os.Chmod(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	first, err := bdStderrAllowError(t, bd, dir, "list")
	if err != nil {
		t.Fatalf("bd list failed: %v\nstderr:\n%s", err, first)
	}
	if strings.Contains(first, "has permissions 0755") {
		t.Errorf("first bd list warned instead of repairing:\n%s", first)
	}
	if n := strings.Count(first, "permissions: 0755 -> 0700"); n != 1 {
		t.Errorf("first bd list printed the repair notice %d times, want once:\nstderr:\n%s", n, first)
	}
	info, err := os.Stat(beadsDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf(".beads perm after bd list = %04o, want 0700", perm)
	}

	second, err := bdStderrAllowError(t, bd, dir, "list")
	if err != nil {
		t.Fatalf("second bd list failed: %v\nstderr:\n%s", err, second)
	}
	if strings.Contains(second, "permissions") {
		t.Errorf("second bd list still mentions permissions:\n%s", second)
	}
}
