//go:build cgo

package main

import (
	"os"
	"testing"
	"time"
)

// TestEmbeddedDeferUntilMinuteDatetime pins bd-uvh4 end to end: bd defer
// --until "YYYY-MM-DD HH:MM" stores that local date and time, and a value that
// starts like a dashed date but is not one is refused without writing. Before
// the fix the minute form fell to the NLP layer, which read "MM-DD" as a clock
// time today, and bd defer wrote that past time after a warning.
func TestEmbeddedDeferUntilMinuteDatetime(t *testing.T) {
	if os.Getenv("BEADS_TEST_EMBEDDED_DOLT") != "1" {
		t.Skip("set BEADS_TEST_EMBEDDED_DOLT=1 to run embedded dolt integration tests")
	}
	t.Parallel()

	bd := buildEmbeddedBD(t)
	dir, _, _ := bdInit(t, bd, "--prefix", "du")

	// Three days out at 14:39 local, so the value is always in the future and
	// its month-day can never be a valid clock time read as today.
	target := time.Now().AddDate(0, 0, 3)
	target = time.Date(target.Year(), target.Month(), target.Day(), 14, 39, 0, 0, time.Local)

	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04"} {
		until := target.Format(layout)
		t.Run(until, func(t *testing.T) {
			issue := bdCreate(t, bd, dir, "Defer until "+until, "--type", "task")
			bdDefer(t, bd, dir, issue.ID, "--until", until)

			got := bdShow(t, bd, dir, issue.ID)
			if got.DeferUntil == nil {
				t.Fatalf("defer_until not set after --until %q", until)
			}
			if !got.DeferUntil.Equal(target) {
				t.Errorf("--until %q stored defer_until %v, want %v", until, got.DeferUntil.UTC(), target.UTC())
			}
		})
	}

	t.Run("malformed dashed date is refused without writing", func(t *testing.T) {
		issue := bdCreate(t, bd, dir, "Defer until malformed", "--type", "task")
		stderr, err := bdStderrAllowError(t, bd, dir, "defer", issue.ID, "--until", "2026-02-30 14:39")
		if err == nil {
			t.Fatalf("bd defer --until \"2026-02-30 14:39\" succeeded; want a non-zero exit\nstderr:\n%s", stderr)
		}
		got := bdShow(t, bd, dir, issue.ID)
		if got.Status != "open" || got.DeferUntil != nil {
			t.Errorf("refused defer wrote anyway: status=%q defer_until=%v", got.Status, got.DeferUntil)
		}
	})
}
