package platform

import (
	"context"
	"testing"
	"time"
)

func TestOverdue(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, Berlin)
	at := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	cases := []struct {
		name string
		last *time.Time
		want bool
	}{
		{"never confirmed", nil, true},
		{"this morning", at(6 * time.Hour), false},
		{"exactly a day", at(24 * time.Hour), false},
		{"a day and a minute", at(24*time.Hour + time.Minute), true},
		{"weeks ago", at(16 * 24 * time.Hour), true},
	}
	for _, c := range cases {
		if got := Overdue(c.last, now); got != c.want {
			t.Errorf("%s: Overdue = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClockJumps(t *testing.T) {
	// now() hands out the wall clock the test sends, one value per read, so
	// every tick sees exactly the time the test set for it.
	walls := make(chan time.Time)
	now := func() time.Time { return <-walls }
	wall := time.Date(2026, 12, 17, 22, 0, 0, 0, Berlin)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tick := make(chan time.Time)
	jumps := clockJumps(ctx, tick, now, time.Minute, 5*time.Minute)
	walls <- wall
	step := func(d time.Duration) {
		wall = wall.Add(d)
		tick <- time.Time{}
		walls <- wall
	}

	// Normal ticks and small drift: no jump.
	for _, d := range []time.Duration{time.Minute, time.Minute + 30*time.Second, 5 * time.Minute} {
		step(d)
	}
	// Asleep overnight: the next tick sees ten hours of wall clock.
	step(10 * time.Hour)
	select {
	case j := <-jumps:
		if j != 10*time.Hour-time.Minute {
			t.Fatalf("jump %s, want 9h59m", j)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no jump reported after the sleep")
	}
	step(time.Minute) // back to normal: nothing more
	select {
	case j := <-jumps:
		t.Fatalf("unexpected second jump %s", j)
	default:
	}
	cancel()
	for range jumps { // drains until closed
	}
}
