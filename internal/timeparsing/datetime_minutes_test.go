package timeparsing

import (
	"testing"
	"time"
)

// TestParseRelativeTimeMinuteDatetime pins bd-uvh4 (upstream GH#8167): a
// zone-less "YYYY-MM-DD HH:MM" or "YYYY-MM-DDTHH:MM" is that date and time in
// now's location. Before the fix it fell through to the NLP layer, which read
// "11-21" of "2026-11-21 14:39" as 11:21 today and dropped the rest.
func TestParseRelativeTimeMinuteDatetime(t *testing.T) {
	est := time.FixedZone("EST", -5*60*60)
	// The reported hit: 2026-11-18 ~14:50 EST.
	now := time.Date(2026, 11, 18, 14, 50, 0, 0, est)
	want := time.Date(2026, 11, 21, 19, 39, 0, 0, time.UTC)

	for _, input := range []string{"2026-11-21 14:39", "2026-11-21T14:39"} {
		t.Run(input, func(t *testing.T) {
			got, err := ParseRelativeTime(input, now)
			if err != nil {
				t.Fatalf("ParseRelativeTime(%q) failed: %v", input, err)
			}
			if !got.Equal(want) {
				t.Errorf("ParseRelativeTime(%q) = %v, want %v", input, got, want)
			}
			if got.Location() != time.UTC {
				t.Errorf("ParseRelativeTime(%q) location = %v, want UTC", input, got.Location())
			}
		})
	}
}

// TestParseRelativeTimeDateOnlyIsLocalMidnight pins the other form named in
// bd-uvh4's done-when: "YYYY-MM-DD" is local midnight of that date.
func TestParseRelativeTimeDateOnlyIsLocalMidnight(t *testing.T) {
	est := time.FixedZone("EST", -5*60*60)
	now := time.Date(2026, 11, 18, 14, 50, 0, 0, est)

	got, err := ParseRelativeTime("2026-11-21", now)
	if err != nil {
		t.Fatalf("ParseRelativeTime(\"2026-11-21\") failed: %v", err)
	}
	if want := time.Date(2026, 11, 21, 5, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("ParseRelativeTime(\"2026-11-21\") = %v, want %v", got, want)
	}
}

// TestParseRelativeTimeRejectsMalformedDashedDate pins that input which starts
// like a dashed date but matches no absolute layout is an error. Handing it to
// the NLP layer would keep a clock-like fragment ("11-21" as 11:21 today) and
// the caller would write a wrong, usually past, time.
func TestParseRelativeTimeRejectsMalformedDashedDate(t *testing.T) {
	now := time.Date(2026, 11, 18, 14, 50, 0, 0, time.UTC)

	for _, input := range []string{
		"2026-02-30",          // invalid calendar date
		"2026-02-30 10:00",    // invalid date with a minute time
		"2026-1-15 08:30",     // unpadded month
		"2026-11-7 08:30",     // unpadded day
		"11-21-2026 14:39",    // other field order
		"2026-11-21 25:00",    // invalid hour
		"2026-11-21 14:60",    // invalid minute
		"2026-11-21 02:39 PM", // 12-hour suffix
		"2026-11-21 14:39Z",   // zone on a minute form
		"2026-11-21 14:39xyz", // trailing text
		"2026-11-21x",         // trailing text on a date
	} {
		t.Run(input, func(t *testing.T) {
			got, err := ParseRelativeTime(input, now)
			if err == nil {
				t.Fatalf("ParseRelativeTime(%q) = %v, want an error", input, got)
			}
			if !got.IsZero() {
				t.Errorf("ParseRelativeTime(%q) time = %v, want zero", input, got)
			}
		})
	}
}

// TestParseRelativeTimeNLPUnaffectedByDateGuard checks that the dashed-date
// guard leaves natural language and compact durations alone.
func TestParseRelativeTimeNLPUnaffectedByDateGuard(t *testing.T) {
	now := time.Date(2026, 11, 18, 14, 50, 0, 0, time.UTC)

	for _, tc := range []struct {
		input string
		want  time.Time
	}{
		{"+30min", time.Date(2026, 11, 18, 15, 20, 0, 0, time.UTC)},
		{"-1d", time.Date(2026, 11, 17, 14, 50, 0, 0, time.UTC)},
		{"tomorrow at 9am", time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := ParseRelativeTime(tc.input, now)
			if err != nil {
				t.Fatalf("ParseRelativeTime(%q) failed: %v", tc.input, err)
			}
			if !got.Equal(tc.want) {
				t.Errorf("ParseRelativeTime(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}
