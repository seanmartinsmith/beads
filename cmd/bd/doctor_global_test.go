package main

import (
	"os"
	"strings"
	"testing"
)

// TestDoctorRefusesGlobal pins bd-jb46: doctor resolves its workspace from the
// path (-C, the positional argument or BEADS_DIR) and never reads --global, so
// `bd --global doctor` inspected the workspace's own database while reading as
// a beads_global report, and `--fix` would have repaired that database
// instead. Until doctor can check beads_global it refuses --global before it
// looks at, or writes to, anything.
func TestDoctorRefusesGlobal(t *testing.T) {
	isolateBeadsDirForTest(t)

	origGlobal, origFix, origJSON := globalFlag, doctorFix, jsonOutput
	globalFlag, doctorFix, jsonOutput = true, true, false
	t.Cleanup(func() { globalFlag, doctorFix, jsonOutput = origGlobal, origFix, origJSON })

	workspace := t.TempDir()

	var err error
	stderr := captureStderr(t, func() {
		err = doctorCmd.RunE(doctorCmd, []string{workspace})
	})
	if err == nil {
		t.Fatalf("bd --global doctor --fix succeeded; want a refusal\nstderr:\n%s", stderr)
	}
	if !strings.Contains(stderr, "does not support --global") {
		t.Errorf("refusal does not name --global:\n%s", stderr)
	}
	if !strings.Contains(stderr, "beads_global") {
		t.Errorf("refusal does not say beads_global is not checked:\n%s", stderr)
	}

	entries, readErr := os.ReadDir(workspace)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Errorf("refused doctor --fix left %d entries in the workspace; want it untouched", len(entries))
	}
}
