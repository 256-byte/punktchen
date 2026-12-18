// Package vehicles estimates where the vehicles approaching an area are
// (ADR-0011). VBB publishes no vehicle positions (DATA_MODEL §7 #16), so a
// vehicle's position comes from its trip's predicted stop times in the
// departures snapshot: Build returns one timed path per vehicle (the stops
// with absolute arrival and departure times), and the app moves the vehicle
// along it by the clock. Pure: no I/O, the caller passes the snapshot, the
// poles of the area and the lookups.
package vehicles

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/256-byte/punktchen/backend/internal/transit/departures"
)

// Source is the part of the departures snapshot the builder reads
// (*departures.Snapshot).
type Source interface {
	Departures(stopID string) []departures.Departure // boardable, by predicted time
	NoPickup(stopID string) []departures.Departure   // last stops, pickup_type 1
	Trip(k departures.TripKey) []departures.Departure
}

// Point is a WGS84 coordinate.
type Point struct{ Lat, Lon float64 }

// Query is one area at one time.
type Query struct {
	Now time.Time
	// Area: the poles whose approaching vehicles are wanted (the provider
	// selects them by distance, ADR-0011: 1 km).
	Area []string
	// Pole returns a pole's coordinates; poles without are left out of a path.
	Pole func(stopID string) (Point, bool)
	// Mode returns a route's mode ("bus", "tram", "ubahn", "sbahn",
	// "regional", "ferry", "other"), as the API names it.
	Mode func(routeID string) string
}

// Config of the selection and the dwell model (ADR-0011 §3, PLAN 11.1).
// Zero values take the defaults.
type Config struct {
	// Horizon: vehicles that reach the area within this time from now.
	Horizon time.Duration
	// JustLeft: vehicles that left a pole of the area at most this long ago.
	JustLeft time.Duration
	// Max vehicles per answer, soonest in the area first.
	Max int
	// Dwell per mode where the predicted arrival equals the departure
	// (DATA_MODEL §7 #37, #38); modes not listed take DefaultDwell's
	// "other".
	Dwell map[string]time.Duration
	// TerminusWait: how long before its departure a vehicle stands at the
	// first stop of its path when nothing came before (its first stop, or
	// the first one inside the scope).
	TerminusWait time.Duration
}

// Defaults (ADR-0011; starting points, tuned on the phone).
const (
	DefaultHorizon      = 10 * time.Minute
	DefaultJustLeft     = 2 * time.Minute
	DefaultMax          = 40
	DefaultTerminusWait = 2 * time.Minute
)

// DefaultDwell per mode: S-Bahn's scheduled median (DATA_MODEL §7 #37);
// bus, tram and U-Bahn have almost no scheduled dwell, so these are
// estimates.
var DefaultDwell = map[string]time.Duration{
	"bus":      15 * time.Second,
	"tram":     20 * time.Second,
	"ubahn":    25 * time.Second,
	"sbahn":    30 * time.Second,
	"regional": 60 * time.Second,
	"ferry":    60 * time.Second,
	"other":    20 * time.Second,
}

func (c Config) withDefaults() Config {
	if c.Horizon <= 0 {
		c.Horizon = DefaultHorizon
	}
	if c.JustLeft <= 0 {
		c.JustLeft = DefaultJustLeft
	}
	if c.Max <= 0 {
		c.Max = DefaultMax
	}
	if c.TerminusWait <= 0 {
		c.TerminusWait = DefaultTerminusWait
	}
	if c.Dwell == nil {
		c.Dwell = DefaultDwell
	}
	return c
}

func (c Config) dwell(mode string) time.Duration {
	if d, ok := c.Dwell[mode]; ok {
		return d
	}
	if d, ok := c.Dwell["other"]; ok {
		return d
	}
	return DefaultDwell["other"]
}

// Vehicle is one trip instance with its timed path.
type Vehicle struct {
	Trip        departures.TripKey
	RouteID     string
	DirectionID int16
	Headsign    string
	Mode        string
	// Realtime: the times toward its next stop are predicted from GTFS-RT
	// (its own or carried from an earlier stop); false: timetable only (the
	// app dims it, ADR-0011).
	Realtime bool
	// Stops of the path, at least one: the stop it left last (or waits
	// at), then the following ones up to the first stop after the area.
	// Arrive ≤ Depart, and Depart ≤ the next stop's Arrive. Between two
	// stops the vehicle moves from Depart to Arrive; before the first
	// Arrive it is not there yet, after the last Arrive it is gone (or
	// beyond the path).
	Stops []Stop
}

// Stop of a path.
type Stop struct {
	StopID   string
	Sequence int32 // stop_sequence in the trip: where it is on the trip's shape
	Point
	Arrive, Depart time.Time
}

// Build returns the vehicles approaching the area of q: trip instances that
// leave (or end at) a pole of the area within [Now − JustLeft, Now +
// Horizon], not cancelled, soonest first, at most Max.
func Build(src Source, q Query, cfg Config) []Vehicle {
	cfg = cfg.withDefaults()
	inArea := make(map[string]bool, len(q.Area))
	for _, id := range q.Area {
		inArea[id] = true
	}

	// Each trip instance once, with when it is first in the area.
	from, to := q.Now.Add(-cfg.JustLeft), q.Now.Add(cfg.Horizon)
	first := map[departures.TripKey]time.Time{}
	note := func(d departures.Departure, at time.Time) {
		if d.Cancelled || at.Before(from) || at.After(to) {
			return
		}
		if t, ok := first[d.Key()]; !ok || at.Before(t) {
			first[d.Key()] = at
		}
	}
	for id := range inArea {
		for _, d := range src.Departures(id) {
			note(d, d.Predicted())
		}
		for _, d := range src.NoPickup(id) {
			note(d, d.PredictedArrival())
		}
	}

	keys := make([]departures.TripKey, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b departures.TripKey) int {
		return cmp.Or(first[a].Compare(first[b]), cmp.Compare(a.TripID, b.TripID), cmp.Compare(a.ServiceDate.String(), b.ServiceDate.String()))
	})

	var out []Vehicle
	for _, k := range keys {
		if len(out) == cfg.Max {
			break
		}
		if v, ok := path(src.Trip(k), inArea, q, cfg); ok {
			out = append(out, v)
		}
	}
	return out
}

// path cuts the vehicle's path out of its trip's stop times (ordered by
// stop_sequence).
func path(all []departures.Departure, inArea map[string]bool, q Query, cfg Config) (Vehicle, bool) {
	if len(all) == 0 || all[0].Cancelled {
		return Vehicle{}, false
	}
	// A pole without coordinates cannot be drawn: the vehicle goes straight
	// from the one before to the one after.
	stops := make([]departures.Departure, 0, len(all))
	points := make([]Point, 0, len(all))
	for _, d := range all {
		if p, ok := q.Pole(d.StopID); ok {
			stops = append(stops, d)
			points = append(points, p)
		}
	}
	if len(stops) == 0 {
		return Vehicle{}, false
	}
	mode := q.Mode(stops[0].RouteID)
	arr, dep := timeline(stops, points, mode, cfg)

	// a: the stop it left last, or is standing at; it waits at the first
	// one until it leaves.
	a := 0
	for i := range stops {
		if !dep[i].After(q.Now) {
			a = i
		}
	}
	end := len(stops) - 1
	if a == end && !dep[end].After(q.Now) {
		return Vehicle{}, false // through the whole window already
	}
	// b: the first stop after the last area stop it reaches within the
	// horizon (a ring line can come back later; that pass is not wanted).
	lastArea := -1
	limit := q.Now.Add(cfg.Horizon)
	for i := a; i < len(stops); i++ {
		if inArea[stops[i].StopID] && !arr[i].After(limit) {
			lastArea = i
		}
	}
	if lastArea < 0 {
		return Vehicle{}, false
	}
	b := min(lastArea+1, end)

	v := Vehicle{
		Trip:        stops[0].Key(),
		RouteID:     stops[0].RouteID,
		DirectionID: stops[0].DirectionID,
		Headsign:    stops[0].Headsign,
		Mode:        mode,
	}
	// Realtime toward its next stop, its own or carried from an earlier
	// stop (spread).
	for i := 0; i <= min(a+1, b); i++ {
		v.Realtime = v.Realtime || stops[i].Realtime
	}
	for i := a; i <= b; i++ {
		v.Stops = append(v.Stops, Stop{StopID: stops[i].StopID, Sequence: stops[i].StopSequence, Point: points[i], Arrive: arr[i], Depart: dep[i]})
	}
	return v, true
}

// timeline applies the dwell model (PLAN 11.1) to predicted times:
//   - stops in the same minute (times are whole minutes, DATA_MODEL §7 #37,
//     #38) are spread by distance up to the next stop with a later time,
//     so the vehicle does not jump between them;
//   - a predicted dwell (departure after arrival) is kept;
//   - otherwise the vehicle arrives the mode's dwell before it leaves, at
//     most half the time since it left the previous stop, so it still
//     moves in between;
//   - the first stop: it stands there TerminusWait before leaving;
//   - the last stop without pickup: it arrives and the trip ends;
//   - times never run backwards (a later stop predicted earlier than the
//     one before is moved up to it).
func timeline(stops []departures.Departure, points []Point, mode string, cfg Config) (arr, dep []time.Time) {
	rawArr, rawDep := spread(stops, points)
	arr = make([]time.Time, len(stops))
	dep = make([]time.Time, len(stops))
	for i, d := range stops {
		a, l := rawArr[i], rawDep[i]
		switch {
		case i == len(stops)-1 && d.NoPickup:
			l = a
		case l.After(a):
		case i == 0:
			a = l.Add(-cfg.TerminusWait)
		default:
			wait := cfg.dwell(mode)
			if half := l.Sub(dep[i-1]) / 2; half < wait {
				wait = max(half, 0)
			}
			a = l.Add(-wait)
		}
		if i > 0 && a.Before(dep[i-1]) {
			a = dep[i-1]
		}
		if l.Before(a) {
			l = a
		}
		arr[i], dep[i] = a, l
	}
	return arr, dep
}

// spread returns the predicted arrival and departure times, with every run
// of consecutive stops at one and the same time (no dwell) spread between
// that time and the next later arrival, by distance along the stops (by
// count if they are at one place). A run at the end stays as it is.
//
// A stop without realtime after one with realtime takes that stop's delay:
// VBB sometimes sends a stop without a delay between delayed ones (bus 120
// in the recorded Wedding feed: −3 min, then the timetable, then −3 min
// again). A departure board shows the timetable there (merge rule), but a
// moving vehicle would fall 3 minutes back and jump.
func spread(stops []departures.Departure, points []Point) (arr, dep []time.Time) {
	n := len(stops)
	arr = make([]time.Time, n)
	dep = make([]time.Time, n)
	var last *departures.Departure // the last stop with realtime
	for i, d := range stops {
		switch {
		case d.Realtime:
			last = &stops[i]
		case last != nil:
			d.Delay, d.ArrivalDelay, d.Realtime = last.Delay, last.Delay, true
		}
		arr[i], dep[i] = d.PredictedArrival(), d.Predicted()
	}
	same := func(k int, t time.Time) bool { return arr[k].Equal(t) && dep[k].Equal(t) }
	for i := 0; i < n; {
		t := dep[i]
		j := i
		for j+1 < n && same(j+1, t) {
			j++
		}
		if j == i || j+1 == n || !arr[j+1].After(t) {
			i = j + 1
			continue
		}
		cum := make([]float64, j+2-i) // distance from stop i
		for k := i + 1; k <= j+1; k++ {
			cum[k-i] = cum[k-1-i] + meters(points[k-1], points[k])
		}
		span := arr[j+1].Sub(t)
		for k := i + 1; k <= j; k++ {
			f := float64(k-i) / float64(j+1-i)
			if total := cum[j+1-i]; total > 0 {
				f = cum[k-i] / total
			}
			at := t.Add(time.Duration(f * float64(span)).Round(time.Second))
			arr[k], dep[k] = at, at
		}
		i = j + 1
	}
	return arr, dep
}

// meters: equirectangular distance, exact enough between neighbouring stops.
func meters(a, b Point) float64 {
	k := math.Cos((a.Lat + b.Lat) / 2 * math.Pi / 180)
	return math.Hypot((a.Lat-b.Lat)*111_320, (a.Lon-b.Lon)*111_320*k)
}
