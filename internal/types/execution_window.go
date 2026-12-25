package types

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ExecutionWindow is a recurring daily time-of-day window, evaluated in a
// fixed IANA timezone, during which deferred background work is allowed to
// start.
//
// The spec is a comma-separated list of "HH:MM-HH:MM" ranges in local time.
// A range whose start is after its end crosses midnight ("22:00-04:00" opens
// at 22:00 and closes at 04:00 the next day). Start is inclusive and end is
// exclusive: a window closing at 04:00 is closed at 04:00:00.
//
// A nil *ExecutionWindow — or one parsed from an empty spec — is disabled:
// callers must treat it as "no restriction" (IsOpenAt is always true and
// NextOpen returns its argument).
type ExecutionWindow struct {
	spec  string
	loc   *time.Location
	spans []executionWindowSpan
}

// executionWindowSpan is one [start, end) range in minutes since midnight.
// start > end means the range wraps past midnight.
type executionWindowSpan struct {
	start int
	end   int
}

// ParseExecutionWindow parses spec in the given timezone. An empty spec
// returns (nil, nil): the feature is off. An empty timezone falls back to
// time.Local (the process TZ), which is what operators configure the rest of
// the deployment with.
func ParseExecutionWindow(spec, timezone string) (*ExecutionWindow, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}

	loc := time.Local
	if tz := strings.TrimSpace(timezone); tz != "" {
		loaded, err := time.LoadLocation(tz)
		if err != nil {
			return nil, fmt.Errorf("execution window: invalid timezone %q: %w", tz, err)
		}
		loc = loaded
	}

	spans := make([]executionWindowSpan, 0, 2)
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("execution window: empty range in %q", spec)
		}
		start, end, err := parseExecutionWindowRange(part)
		if err != nil {
			return nil, err
		}
		spans = append(spans, executionWindowSpan{start: start, end: end})
	}
	return &ExecutionWindow{spec: spec, loc: loc, spans: spans}, nil
}

// parseExecutionWindowRange parses one "HH:MM-HH:MM" range into minutes since
// midnight.
func parseExecutionWindowRange(s string) (int, int, error) {
	left, right, ok := strings.Cut(s, "-")
	if !ok {
		return 0, 0, fmt.Errorf("execution window: range %q must be HH:MM-HH:MM", s)
	}
	start, err := parseExecutionWindowClock(left)
	if err != nil {
		return 0, 0, fmt.Errorf("execution window: range %q: %w", s, err)
	}
	end, err := parseExecutionWindowClock(right)
	if err != nil {
		return 0, 0, fmt.Errorf("execution window: range %q: %w", s, err)
	}
	if start == end {
		return 0, 0, fmt.Errorf("execution window: range %q has identical start and end", s)
	}
	return start, end, nil
}

// parseExecutionWindowClock parses "HH:MM" into minutes since midnight.
func parseExecutionWindowClock(s string) (int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, fmt.Errorf("clock %q must be HH:MM", s)
	}
	hour, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil {
		return 0, fmt.Errorf("clock %q has a non-numeric hour", s)
	}
	minute, err := strconv.Atoi(strings.TrimSpace(m))
	if err != nil {
		return 0, fmt.Errorf("clock %q has a non-numeric minute", s)
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("clock %q is out of range", s)
	}
	return hour*60 + minute, nil
}

// Enabled reports whether the window actually constrains execution. A nil
// window is disabled.
func (w *ExecutionWindow) Enabled() bool {
	return w != nil && len(w.spans) > 0
}

// Spec returns the original spec text, for logging.
func (w *ExecutionWindow) Spec() string {
	if w == nil {
		return ""
	}
	return w.spec
}

// String reports the spec together with the timezone it is evaluated in.
func (w *ExecutionWindow) String() string {
	if w == nil {
		return ""
	}
	return fmt.Sprintf("%s (%s)", w.spec, w.loc)
}

// IsOpenAt reports whether t falls inside the window. A disabled window is
// always open.
func (w *ExecutionWindow) IsOpenAt(t time.Time) bool {
	if !w.Enabled() {
		return true
	}
	lt := t.In(w.loc)
	minute := lt.Hour()*60 + lt.Minute()
	for _, span := range w.spans {
		if span.start < span.end {
			if minute >= span.start && minute < span.end {
				return true
			}
			continue
		}
		// Overnight range: [start, 24:00) ∪ [00:00, end).
		if minute >= span.start || minute < span.end {
			return true
		}
	}
	return false
}

// ExecutionWindowClosedError reports that deferred work was refused because
// the execution window is closed. The message names the next opening so an
// operator can retry when work is allowed to start.
type ExecutionWindowClosedError struct {
	NextOpen time.Time
}

func (e *ExecutionWindowClosedError) Error() string {
	if e == nil {
		return "execution window is closed"
	}
	return "execution window is closed; next opening at " + e.NextOpen.Format(time.RFC3339)
}

// NextOpen returns the earliest instant at or after t at which the window is
// open. If t already falls inside the window it is returned unchanged; a
// disabled window returns t as well.
func (w *ExecutionWindow) NextOpen(t time.Time) time.Time {
	if !w.Enabled() || w.IsOpenAt(t) {
		return t
	}
	lt := t.In(w.loc)
	var next time.Time
	for _, span := range w.spans {
		candidate := time.Date(lt.Year(), lt.Month(), lt.Day(),
			span.start/60, span.start%60, 0, 0, w.loc)
		if !candidate.After(lt) {
			// Today's opening has already passed (the window is closed now,
			// so we cannot be inside it) — the next opening is tomorrow.
			candidate = time.Date(lt.Year(), lt.Month(), lt.Day()+1,
				span.start/60, span.start%60, 0, 0, w.loc)
		}
		if next.IsZero() || candidate.Before(next) {
			next = candidate
		}
	}
	return next
}
