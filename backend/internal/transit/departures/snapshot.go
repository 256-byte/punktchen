package departures

import (
	"cmp"
	"slices"
	"time"
)

// Snapshot is the published state of the departures (ADR-0005). It is
// immutable: once published it is never changed, so any number of goroutines
// read it without locks. A newer state is a new Snapshot.
//
// It holds the schedule window with realtime merged in (task 4.4).
type Snapshot struct {
	// Version increases with every published snapshot, also across restarts
	// (see Builder). It goes into cache keys and ETags.
	Version     uint64
	GeneratedAt time.Time
	// ScheduleID is the schedule the departures come from (Window.ScheduleID).
	ScheduleID int64
	// From, To: the window covered, half-open like Window.
	From, To time.Time
	// RealtimeFeedTime is the header.timestamp of the realtime feed merged
	// in; zero without realtime data. Health and realtimeAgeSeconds use it.
	RealtimeFeedTime time.Time

	deps   []Departure            // boardable ones, grouped by StopID, each group sorted by predicted time
	byStop map[string][]Departure // StopID → its group in deps
	trips  []Departure            // all stop times (boardable or not), grouped by trip instance, by stop_sequence
	byTrip map[TripKey][]Departure
	ends   map[string][]Departure // StopID → its stop times without pickup (last stops, pickup_type 1)
}

// TripKey identifies a trip instance: the static trip_id and its service
// day (the same trip_id runs on many days).
type TripKey struct {
	TripID      string
	ServiceDate ServiceDay
}

// Key is the trip instance of d.
func (d Departure) Key() TripKey { return TripKey{TripID: d.TripID, ServiceDate: d.ServiceDate} }

// newSnapshot groups the departures of window w (deps: w.Departures with
// realtime merged in, see Builder) by pole and sorts each group by
// predicted time. It copies them, so the snapshot shares no memory with its
// input.
func newSnapshot(version uint64, generatedAt time.Time, w *Window, deps []Departure, feedTime time.Time) *Snapshot {
	boardable := make([]Departure, 0, len(deps))
	var noPickup []Departure
	for _, d := range deps {
		if d.Boardable() {
			boardable = append(boardable, d)
		} else {
			noPickup = append(noPickup, d)
		}
	}
	_, ends := groupBy(noPickup, func(d Departure) string { return d.StopID })
	grouped, byStop := groupBy(boardable, func(d Departure) string { return d.StopID })
	for _, group := range byStop {
		// A late vehicle can leave after the next one: order by when it
		// leaves (stable: equal times keep the schedule order).
		slices.SortStableFunc(group, func(a, b Departure) int { return a.Predicted().Compare(b.Predicted()) })
	}
	trips, byTrip := groupBy(deps, Departure.Key)
	for _, group := range byTrip {
		slices.SortStableFunc(group, func(a, b Departure) int { return cmp.Compare(a.StopSequence, b.StopSequence) })
	}

	return &Snapshot{
		Version:          version,
		GeneratedAt:      generatedAt,
		ScheduleID:       w.ScheduleID,
		From:             w.From,
		To:               w.To,
		RealtimeFeedTime: feedTime,
		deps:             grouped,
		byStop:           byStop,
		trips:            trips,
		byTrip:           byTrip,
		ends:             ends,
	}
}

// groupBy copies deps into one new array grouped by key (counting sort:
// stable, so each group keeps the input order) and returns the array and
// each key's group in it. Groups are full slice expressions: a reader's
// append cannot reach the next group.
func groupBy[K comparable](deps []Departure, key func(Departure) K) ([]Departure, map[K][]Departure) {
	count := map[K]int{}
	var order []K
	for _, d := range deps {
		k := key(d)
		if count[k] == 0 {
			order = append(order, k)
		}
		count[k]++
	}
	next := make(map[K]int, len(order)) // next free index per key
	off := 0
	for _, k := range order {
		next[k] = off
		off += count[k]
	}
	grouped := make([]Departure, len(deps))
	for _, d := range deps {
		k := key(d)
		grouped[next[k]] = d
		next[k]++
	}
	groups := make(map[K][]Departure, len(order))
	for _, k := range order {
		end := next[k]
		start := end - count[k]
		groups[k] = grouped[start:end:end]
	}
	return grouped, groups
}

// Departures returns the departures at a pole, sorted by predicted time
// (scheduled time plus delay); nil if none.
// The slice belongs to the snapshot: read it, never modify it.
func (s *Snapshot) Departures(stopID string) []Departure {
	return s.byStop[stopID]
}

// Trip returns the stop times of a trip instance inside the window and the
// scope, boardable or not (its last stop, pickup_type 1), ordered by
// stop_sequence; nil if none. Realtime is merged in; skipped stops are
// gone. The slice belongs to the snapshot: read it, never modify it.
func (s *Snapshot) Trip(k TripKey) []Departure {
	return s.byTrip[k]
}

// NoPickup returns the stop times at a pole where nobody boards (trips
// ending here, pickup_type 1), in window order; nil if none. Vehicle paths
// use them for trips that end near the user. Read only.
func (s *Snapshot) NoPickup(stopID string) []Departure {
	return s.ends[stopID]
}

// Len is the number of boardable departures in the snapshot.
func (s *Snapshot) Len() int { return len(s.deps) }

// Stops is the number of poles with at least one departure.
func (s *Snapshot) Stops() int { return len(s.byStop) }
