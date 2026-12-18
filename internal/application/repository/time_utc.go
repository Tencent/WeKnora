package repository

import "time"

func normalizeTimeUTC(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC()
}

func normalizeTimePtrUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func normalizeAnyTimeUTC(v interface{}) interface{} {
	switch tv := v.(type) {
	case time.Time:
		return normalizeTimeUTC(tv)
	case *time.Time:
		return normalizeTimePtrUTC(tv)
	default:
		return v
	}
}
