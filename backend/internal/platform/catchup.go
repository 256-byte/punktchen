package platform

import (
	"context"
	"time"
)

// CatchUpAfter is how old the last confirmation of an upstream dataset may
// be before a daily import runs at once instead of at its slot: the machine
// was off or asleep at the slot (ARCHITECTURE §3.1).
const CatchUpAfter = 24 * time.Hour

// Overdue reports whether a daily import should run now: it was never
// confirmed (last is nil) or last more than CatchUpAfter before now.
func Overdue(last *time.Time, now time.Time) bool {
	return last == nil || now.Sub(*last) > CatchUpAfter
}

// Clock jump detection (ARCHITECTURE §3.1): Go timers run on the monotonic
// clock, which stops while the machine sleeps, so a timer for the daily slot
// fires late by the time asleep. A wall clock that moved ahead of the ticker
// is how a long-running process notices the sleep.
const (
	clockCheckEvery = time.Minute
	clockJumpMin    = 5 * time.Minute
)

// ClockJumps checks the wall clock every minute and sends how far it jumped
// ahead when it moved more than five minutes past the check interval (the
// machine woke up, or the clock was set forward). The channel holds one
// pending jump and is closed when ctx is done.
func ClockJumps(ctx context.Context) <-chan time.Duration {
	t := time.NewTicker(clockCheckEvery)
	ch := clockJumps(ctx, t.C, time.Now, clockCheckEvery, clockJumpMin)
	go func() { <-ctx.Done(); t.Stop() }()
	return ch
}

// clockJumps is ClockJumps on any tick source and clock (tests).
func clockJumps(ctx context.Context, tick <-chan time.Time, now func() time.Time, every, min time.Duration) <-chan time.Duration {
	ch := make(chan time.Duration, 1)
	go func() {
		defer close(ch)
		last := now().Round(0) // wall clock only
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick:
			}
			cur := now().Round(0)
			if jump := cur.Sub(last) - every; jump > min {
				select {
				case ch <- jump:
				default: // one pending jump is enough
				}
			}
			last = cur
		}
	}()
	return ch
}
