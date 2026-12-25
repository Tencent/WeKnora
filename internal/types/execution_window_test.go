package types

import (
	"testing"
	"time"
)

func mustExecutionWindow(t *testing.T, spec, tz string) *ExecutionWindow {
	t.Helper()
	window, err := ParseExecutionWindow(spec, tz)
	if err != nil {
		t.Fatalf("ParseExecutionWindow(%q, %q) returned error: %v", spec, tz, err)
	}
	if window == nil {
		t.Fatalf("ParseExecutionWindow(%q, %q) returned nil window", spec, tz)
	}
	return window
}

func mustLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("time.LoadLocation(%q): %v", name, err)
	}
	return loc
}

// An empty spec disables the feature; a nil window must behave as "no
// restriction" so callers can pass it around without nil checks.
func TestExecutionWindowEmptySpecIsDisabled(t *testing.T) {
	window, err := ParseExecutionWindow("  ", "Asia/Shanghai")
	if err != nil {
		t.Fatalf("empty spec must not error, got %v", err)
	}
	if window != nil {
		t.Fatalf("empty spec must return nil window, got %+v", window)
	}

	var nilWindow *ExecutionWindow
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for name, w := range map[string]*ExecutionWindow{"nil": nilWindow, "parsed-empty": window} {
		if w.Enabled() {
			t.Errorf("%s window: Enabled() = true, want false", name)
		}
		if !w.IsOpenAt(now) {
			t.Errorf("%s window: IsOpenAt(now) = false, want true", name)
		}
		if got := w.NextOpen(now); !got.Equal(now) {
			t.Errorf("%s window: NextOpen(now) = %v, want %v", name, got, now)
		}
	}
}

func TestParseExecutionWindowRejectsInvalidSpecs(t *testing.T) {
	cases := []struct {
		name string
		spec string
		tz   string
	}{
		{"missing end", "22:00", "Asia/Shanghai"},
		{"missing colon", "2200-0400", "Asia/Shanghai"},
		{"hour out of range", "22:00-25:00", "Asia/Shanghai"},
		{"minute out of range", "22:00-04:60", "Asia/Shanghai"},
		{"identical start and end", "22:00-22:00", "Asia/Shanghai"},
		{"trailing comma", "22:00-04:00,", "Asia/Shanghai"},
		{"three parts", "22:00-04:00-06:00", "Asia/Shanghai"},
		{"non numeric hour", "ab:00-04:00", "Asia/Shanghai"},
		{"unknown timezone", "22:00-04:00", "Mars/Olympus"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			window, err := ParseExecutionWindow(tc.spec, tc.tz)
			if err == nil {
				t.Fatalf("ParseExecutionWindow(%q, %q) = %+v, want error", tc.spec, tc.tz, window)
			}
		})
	}
}

func TestExecutionWindowOvernightRange(t *testing.T) {
	loc := mustLocation(t, "Asia/Shanghai")
	window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")

	cases := []struct {
		at   time.Time
		want bool
	}{
		{time.Date(2026, 12, 17, 21, 59, 0, 0, loc), false},
		{time.Date(2026, 12, 17, 22, 0, 0, 0, loc), true},
		{time.Date(2026, 12, 17, 23, 30, 0, 0, loc), true},
		{time.Date(2026, 12, 18, 0, 0, 0, 0, loc), true},
		{time.Date(2026, 12, 18, 3, 59, 0, 0, loc), true},
		{time.Date(2026, 12, 18, 4, 0, 0, 0, loc), false},
		{time.Date(2026, 12, 17, 12, 0, 0, 0, loc), false},
	}
	for _, tc := range cases {
		if got := window.IsOpenAt(tc.at); got != tc.want {
			t.Errorf("IsOpenAt(%s) = %v, want %v", tc.at.Format(time.RFC3339), got, tc.want)
		}
	}
}

func TestExecutionWindowSameDayRange(t *testing.T) {
	loc := mustLocation(t, "UTC")
	window := mustExecutionWindow(t, "09:00-18:00", "UTC")

	for _, tc := range []struct {
		at   time.Time
		want bool
	}{
		{time.Date(2026, 12, 17, 8, 59, 0, 0, loc), false},
		{time.Date(2026, 12, 17, 9, 0, 0, 0, loc), true},
		{time.Date(2026, 12, 17, 17, 59, 0, 0, loc), true},
		{time.Date(2026, 12, 17, 18, 0, 0, 0, loc), false},
	} {
		if got := window.IsOpenAt(tc.at); got != tc.want {
			t.Errorf("IsOpenAt(%s) = %v, want %v", tc.at.Format(time.RFC3339), got, tc.want)
		}
	}
}

func TestExecutionWindowMultipleRanges(t *testing.T) {
	loc := mustLocation(t, "Asia/Shanghai")
	window := mustExecutionWindow(t, "22:00-04:00, 06:00-08:00", "Asia/Shanghai")

	for _, tc := range []struct {
		hour int
		want bool
	}{
		{5, false}, // between the two ranges
		{6, true},
		{7, true},
		{8, false},
		{2, true},
	} {
		at := time.Date(2026, 12, 17, tc.hour, 0, 0, 0, loc)
		if got := window.IsOpenAt(at); got != tc.want {
			t.Errorf("IsOpenAt(%02d:00) = %v, want %v", tc.hour, got, tc.want)
		}
	}
}

func TestExecutionWindowNextOpen(t *testing.T) {
	loc := mustLocation(t, "Asia/Shanghai")

	t.Run("overnight", func(t *testing.T) {
		window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")
		cases := []struct {
			name string
			at   time.Time
			want time.Time
		}{
			{
				name: "daytime opens tonight",
				at:   time.Date(2026, 12, 17, 10, 0, 0, 0, loc),
				want: time.Date(2026, 12, 17, 22, 0, 0, 0, loc),
			},
			{
				name: "right after close opens tonight",
				at:   time.Date(2026, 12, 17, 4, 0, 0, 0, loc),
				want: time.Date(2026, 12, 17, 22, 0, 0, 0, loc),
			},
			{
				name: "already open returns the input",
				at:   time.Date(2026, 12, 17, 23, 0, 0, 0, loc),
				want: time.Date(2026, 12, 17, 23, 0, 0, 0, loc),
			},
			{
				name: "inside overnight tail returns the input",
				at:   time.Date(2026, 12, 18, 3, 0, 0, 0, loc),
				want: time.Date(2026, 12, 18, 3, 0, 0, 0, loc),
			},
		}
		for _, tc := range cases {
			if got := window.NextOpen(tc.at); !got.Equal(tc.want) {
				t.Errorf("%s: NextOpen(%s) = %s, want %s", tc.name,
					tc.at.Format(time.RFC3339), got.Format(time.RFC3339), tc.want.Format(time.RFC3339))
			}
		}
	})

	t.Run("multiple ranges picks the nearest opening", func(t *testing.T) {
		window := mustExecutionWindow(t, "22:00-04:00,06:00-08:00", "Asia/Shanghai")
		at := time.Date(2026, 12, 17, 5, 0, 0, 0, loc)
		want := time.Date(2026, 12, 17, 6, 0, 0, 0, loc)
		if got := window.NextOpen(at); !got.Equal(want) {
			t.Errorf("NextOpen(%s) = %s, want %s",
				at.Format(time.RFC3339), got.Format(time.RFC3339), want.Format(time.RFC3339))
		}

		at = time.Date(2026, 12, 17, 8, 30, 0, 0, loc)
		want = time.Date(2026, 12, 17, 22, 0, 0, 0, loc)
		if got := window.NextOpen(at); !got.Equal(want) {
			t.Errorf("NextOpen(%s) = %s, want %s",
				at.Format(time.RFC3339), got.Format(time.RFC3339), want.Format(time.RFC3339))
		}
	})
}

// The window is defined in local time: the same instant can be open in one
// timezone and closed in another. Getting this wrong is the bug #3259
// documented (UTC container firing a 02:00 window at 10:00 Beijing time).
func TestExecutionWindowEvaluatesInItsTimezone(t *testing.T) {
	instant := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC) // 09:00 Asia/Shanghai

	china := mustExecutionWindow(t, "09:00-10:00", "Asia/Shanghai")
	if !china.IsOpenAt(instant) {
		t.Fatal("09:00-10:00 Asia/Shanghai must be open at 01:00 UTC")
	}

	utc := mustExecutionWindow(t, "09:00-10:00", "UTC")
	if utc.IsOpenAt(instant) {
		t.Fatal("09:00-10:00 UTC must be closed at 01:00 UTC")
	}
}

func TestExecutionWindowClosedErrorNamesNextOpening(t *testing.T) {
	window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")
	loc := mustLocation(t, "Asia/Shanghai")
	closedAt := time.Date(2026, 12, 17, 10, 0, 0, 0, loc)
	err := &ExecutionWindowClosedError{NextOpen: window.NextOpen(closedAt)}
	want := "execution window is closed; next opening at 2026-12-17T22:00:00+08:00"
	if err.Error() != want {
		t.Fatalf("Error() = %q, want %q", err.Error(), want)
	}
	var nilErr *ExecutionWindowClosedError
	if nilErr.Error() != "execution window is closed" {
		t.Fatalf("nil Error() = %q", nilErr.Error())
	}
}
