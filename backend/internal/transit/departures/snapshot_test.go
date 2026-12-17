package departures

import (
	"slices"
	"testing"
	"time"
)

// TestSnapshotTrips: departure boards see boardable stops only, the trip
// index sees every stop of a trip instance in stop_sequence order (task 11.1).
func TestSnapshotTrips(t *testing.T) {
	t0 := at(t, "2026-11-10T08:00:00+01:00")
	mon, tue := ServiceDay{2026, 11, 9}, ServiceDay{2026, 11, 10}
	stop := func(trip string, day ServiceDay, seq int32, pole string, min int, noPickup bool) Departure {
		return Departure{TripID: trip, ServiceDate: day, StopID: pole, StopSequence: seq, Scheduled: t0.Add(time.Duration(min) * time.Minute), NoPickup: noPickup}
	}
	// Input as the loader returns it: sorted by time, then pole, then trip.
	deps := []Departure{
		stop("a", tue, 1, "p1", 0, true), // pickup_type 1
		stop("b", tue, 5, "p1", 1, false),
		stop("a", tue, 2, "p2", 2, false),
		stop("a", mon, 2, "p2", 2, false), // same trip_id, another service day
		stop("b", tue, 6, "p2", 3, false),
		stop("a", tue, 3, "p3", 4, true),  // last stop
		stop("b", tue, 4, "p0", 5, false), // comes last in the input: the index orders by sequence
	}
	s := newSnapshot(1, t0, &Window{From: t0, To: t0.Add(time.Hour)}, deps, time.Time{})

	if s.Len() != 5 {
		t.Errorf("Len %d, want 5 boardable", s.Len())
	}
	if got := s.Departures("p1"); len(got) != 1 || got[0].TripID != "b" {
		t.Errorf("p1 departures %v, want only trip b", got)
	}
	if s.Departures("p3") != nil {
		t.Error("a last stop must not be on a departure board")
	}
	if got := s.NoPickup("p3"); len(got) != 1 || got[0].TripID != "a" {
		t.Errorf("p3 stop times without pickup %v, want trip a's last stop", got)
	}
	if got := s.NoPickup("p1"); len(got) != 1 || got[0].StopSequence != 1 {
		t.Errorf("p1 stop times without pickup %v, want trip a's first stop", got)
	}

	seqs := func(k TripKey) []int32 {
		var out []int32
		for _, d := range s.Trip(k) {
			out = append(out, d.StopSequence)
		}
		return out
	}
	for _, c := range []struct {
		key  TripKey
		want []int32
	}{
		{TripKey{"a", tue}, []int32{1, 2, 3}},
		{TripKey{"a", mon}, []int32{2}},
		{TripKey{"b", tue}, []int32{4, 5, 6}},
		{TripKey{"c", tue}, nil},
	} {
		if got := seqs(c.key); !slices.Equal(got, c.want) {
			t.Errorf("Trip(%v) sequences %v, want %v", c.key, got, c.want)
		}
	}

	_ = append(s.Trip(TripKey{"a", tue}), Departure{TripID: "intruder"})
	if got := seqs(TripKey{"a", mon}); !slices.Equal(got, []int32{2}) {
		t.Errorf("append to one trip changed another: %v", got)
	}
	if k := deps[2].Key(); k != (TripKey{"a", tue}) {
		t.Errorf("Key %v", k)
	}
}

func TestPredictedArrival(t *testing.T) {
	t0 := at(t, "2026-11-10T08:00:00+01:00")
	d := Departure{Scheduled: t0}
	if !d.ScheduledArrival().Equal(t0) || !d.PredictedArrival().Equal(t0) {
		t.Errorf("no arrival: %v / %v, want the departure", d.ScheduledArrival(), d.PredictedArrival())
	}
	d.Arrival = t0.Add(-30 * time.Second)
	d.Delay, d.ArrivalDelay, d.Realtime = 120, 60, true
	if got := d.PredictedArrival(); !got.Equal(t0.Add(30 * time.Second)) {
		t.Errorf("predicted arrival %v", got)
	}
	if got := d.Predicted(); !got.Equal(t0.Add(2 * time.Minute)) {
		t.Errorf("predicted departure %v", got)
	}
}
