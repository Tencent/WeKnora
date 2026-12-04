package datasource

import (
	"testing"
	"time"
)

func TestDefaultSyncScheduleUsesBeijingEvenOnUTCHost(t *testing.T) {
	s := NewScheduler(nil, nil, nil)
	if s.cron.Location().String() != "Asia/Shanghai" {
		t.Fatalf("location = %s", s.cron.Location())
	}
	parsed, err := syncScheduleParser.Parse(DefaultSyncSchedule)
	if err != nil {
		t.Fatal(err)
	}
	for _, clock := range []string{"2026-12-04T17:59:00Z", "2026-12-04T18:00:00Z"} {
		anchor, _ := time.Parse(time.RFC3339, clock)
		next := parsed.Next(anchor.In(s.cron.Location()))
		if next.Hour() != 2 || next.Minute() != 0 || next.Second() != 0 || !next.After(anchor) {
			t.Fatalf("next(%s) = %s", anchor, next)
		}
	}
}
