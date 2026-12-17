package vehicles

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/256-byte/punktchen/backend/internal/platform"
	"github.com/256-byte/punktchen/backend/internal/transit/departures"
)

// fakeSource indexes stop times like the departures snapshot does.
type fakeSource struct {
	byStop, noPickup map[string][]departures.Departure
	byTrip           map[departures.TripKey][]departures.Departure
}

func source(deps ...[]departures.Departure) *fakeSource {
	f := &fakeSource{map[string][]departures.Departure{}, map[string][]departures.Departure{}, map[departures.TripKey][]departures.Departure{}}
	for _, trip := range deps {
		for _, d := range trip {
			if d.Boardable() {
				f.byStop[d.StopID] = append(f.byStop[d.StopID], d)
			} else {
				f.noPickup[d.StopID] = append(f.noPickup[d.StopID], d)
			}
			f.byTrip[d.Key()] = append(f.byTrip[d.Key()], d)
		}
	}
	for _, l := range f.byTrip {
		slices.SortFunc(l, func(a, b departures.Departure) int { return cmp.Compare(a.StopSequence, b.StopSequence) })
	}
	return f
}

func (f *fakeSource) Departures(id string) []departures.Departure { return f.byStop[id] }
func (f *fakeSource) NoPickup(id string) []departures.Departure   { return f.noPickup[id] }
func (f *fakeSource) Trip(k departures.TripKey) []departures.Departure {
	return f.byTrip[k]
}

var day = departures.ServiceDay{Year: 2026, Month: time.November, Day: 10}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v.In(platform.Berlin)
}

// trip builds a trip on day: "pole@HH:MM[:SS]" per stop, departure times;
// "pole@08:00<07:59:30" also sets the arrival. The last stop has no pickup.
func trip(t *testing.T, id, route string, stops ...string) []departures.Departure {
	t.Helper()
	var out []departures.Departure
	for i, s := range stops {
		pole, times, _ := strings.Cut(s, "@")
		depS, arrS, hasArr := strings.Cut(times, "<")
		d := departures.Departure{
			TripID: id, ServiceDate: day, StopID: pole, StopSequence: int32(i + 1), RouteID: route,
			Headsign: "End", Scheduled: clock(t, depS), NoPickup: i == len(stops)-1,
		}
		if hasArr {
			d.Arrival = clock(t, arrS)
		}
		out = append(out, d)
	}
	return out
}

func clock(t *testing.T, s string) time.Time {
	t.Helper()
	if strings.Count(s, ":") == 1 {
		s += ":00"
	}
	return at(t, "2026-11-10T"+s+"+01:00")
}

func delayed(deps []departures.Departure, secs int32) []departures.Departure {
	out := slices.Clone(deps)
	for i := range out {
		out[i].Delay, out[i].ArrivalDelay, out[i].Realtime = secs, secs, true
	}
	return out
}

func without(deps []departures.Departure, pole string) []departures.Departure {
	return slices.DeleteFunc(slices.Clone(deps), func(d departures.Departure) bool { return d.StopID == pole })
}

// poles p0..p9 on a line.
func pole(id string) (Point, bool) {
	if len(id) != 2 || id[0] != 'p' {
		return Point{}, false
	}
	return Point{Lat: 52.5, Lon: 13.3 + float64(id[1]-'0')*0.002}, true
}

func modeOf(route string) string {
	m, _, _ := strings.Cut(route, "-")
	return m
}

// show writes each vehicle as "trip[*]: pole arrive-depart, …" (* = realtime).
func show(vs []Vehicle) string {
	var lines []string
	for _, v := range vs {
		var stops []string
		for _, s := range v.Stops {
			stops = append(stops, fmt.Sprintf("%s %s-%s", s.StopID, s.Arrive.Format(time.TimeOnly), s.Depart.Format(time.TimeOnly)))
		}
		rt := ""
		if v.Realtime {
			rt = "*"
		}
		lines = append(lines, v.Trip.TripID+rt+": "+strings.Join(stops, ", "))
	}
	return strings.Join(lines, "\n")
}

// TestBuild covers PLAN 11.1: selection, cut and dwell rules.
func TestBuild(t *testing.T) {
	// T1: a bus along p1..p6, two minutes apart, from 08:00.
	t1 := trip(t, "T1", "bus-1", "p1@08:00", "p2@08:02", "p3@08:04", "p4@08:06", "p5@08:08", "p6@08:10")
	area := []string{"p3", "p4"}

	cancelled := slices.Clone(t1)
	for i := range cancelled {
		cancelled[i].Cancelled = true
	}
	backwards := delayed(t1, 0)
	backwards[2].Delay, backwards[2].ArrivalDelay = -180, -180 // p3 predicted at 08:01, before p2 leaves

	for _, c := range []struct {
		name string
		now  string
		area []string
		src  *fakeSource
		cfg  Config
		want string
	}{
		{
			name: "between stops: from the stop it left to the first one after the area",
			now:  "08:03", src: source(t1),
			want: "T1: p2 08:01:45-08:02:00, p3 08:03:45-08:04:00, p4 08:05:45-08:06:00, p5 08:07:45-08:08:00",
		},
		{
			name: "late: realtime delay shifts every time",
			now:  "08:03", src: source(delayed(t1, 120)),
			want: "T1*: p1 08:00:00-08:02:00, p2 08:03:45-08:04:00, p3 08:05:45-08:06:00, p4 08:07:45-08:08:00, p5 08:09:45-08:10:00",
		},
		{
			name: "early",
			now:  "08:03", src: source(delayed(t1, -60)),
			want: "T1*: p3 08:02:45-08:03:00, p4 08:04:45-08:05:00, p5 08:06:45-08:07:00",
		},
		{
			name: "cancelled: not shown",
			now:  "08:03", src: source(cancelled),
			want: "",
		},
		{
			name: "skipped stop (gone after the merge): straight on",
			now:  "08:03", src: source(without(t1, "p3")),
			want: "T1: p2 08:01:45-08:02:00, p4 08:05:45-08:06:00, p5 08:07:45-08:08:00",
		},
		{
			name: "not started: waits at its first stop TerminusWait before leaving; p4 is beyond the horizon",
			now:  "07:55", src: source(t1),
			want: "T1: p1 07:58:00-08:00:00, p2 08:01:45-08:02:00, p3 08:03:45-08:04:00, p4 08:05:45-08:06:00",
		},
		{
			name: "beyond the horizon: not shown",
			now:  "07:50", src: source(t1),
			want: "",
		},
		{
			name: "area pole beyond the horizon is not part of the path",
			now:  "07:56", area: []string{"p3", "p6"}, src: source(t1),
			want: "T1: p1 07:58:00-08:00:00, p2 08:01:45-08:02:00, p3 08:03:45-08:04:00, p4 08:05:45-08:06:00",
		},
		{
			name: "ends in the area: found by its last stop, path ends there",
			now:  "08:03", src: source(trip(t, "E", "bus-2", "p1@08:00", "p2@08:02", "p4@08:06")),
			want: "E: p2 08:01:45-08:02:00, p4 08:06:00-08:06:00",
		},
		{
			name: "just left the area",
			now:  "08:07:30", src: source(t1),
			want: "T1: p4 08:05:45-08:06:00, p5 08:07:45-08:08:00",
		},
		{
			name: "left the area too long ago: not shown",
			now:  "08:09", src: source(t1),
			want: "",
		},
		{
			name: "ring line passing the area twice: only the pass within the horizon",
			now:  "08:03", src: source(trip(t, "R", "sbahn-41", "p2@08:02", "p3@08:04", "p5@08:20", "p7@08:40", "p3@09:00", "p8@09:02")),
			want: "R: p2 08:00:00-08:02:00, p3 08:03:30-08:04:00, p5 08:19:30-08:20:00",
		},
		{
			name: "predicted dwell is kept (S-Bahn, DATA_MODEL §7 #37)",
			now:  "08:03", src: source(trip(t, "S", "sbahn-1", "p2@08:02", "p3@08:04<08:03:10", "p5@08:08")),
			want: "S: p2 08:00:00-08:02:00, p3 08:03:10-08:04:00, p5 08:08:00-08:08:00",
		},
		{
			name: "dwell at most half the time since the previous stop",
			now:  "08:03", src: source(trip(t, "H", "regional-1", "p2@08:02", "p3@08:03:20", "p5@08:08")),
			want: "H: p2 08:00:00-08:02:00, p3 08:02:40-08:03:20, p5 08:08:00-08:08:00",
		},
		{
			name: "stops in the same minute are spread by distance to the next later one",
			now:  "08:03", area: []string{"p5"}, src: source(trip(t, "M", "bus-4", "p1@08:02", "p2@08:04", "p3@08:04", "p5@08:04", "p6@08:06", "p7@08:08")),
			// p2→p3 is 1 of 4 steps to p6, p2→p5 3 of 4: 08:04:30, 08:05:30; then
			// the dwell, at most half the time since the stop before.
			want: "M: p1 08:00:00-08:02:00, p2 08:03:45-08:04:00, p3 08:04:15-08:04:30, p5 08:05:15-08:05:30, p6 08:05:45-08:06:00",
		},
		{
			name: "a stop without realtime between delayed ones keeps the delay",
			now:  "08:03", src: source(func() []departures.Departure {
				d := delayed(t1, -60)
				d[3].Delay, d[3].ArrivalDelay, d[3].Realtime = 0, 0, false // p4: VBB sent no delay
				return d
			}()),
			want: "T1*: p3 08:02:45-08:03:00, p4 08:04:45-08:05:00, p5 08:06:45-08:07:00",
		},
		{
			name: "times never run backwards",
			now:  "07:59", src: source(backwards),
			want: "T1*: p1 07:58:00-08:00:00, p2 08:01:45-08:02:00, p3 08:02:00-08:02:00, p4 08:05:45-08:06:00, p5 08:07:45-08:08:00",
		},
		{
			name: "pole without coordinates is left out",
			now:  "08:03", src: source(trip(t, "X", "bus-3", "p2@08:02", "unknown@08:03", "p3@08:04", "p5@08:08")),
			want: "X: p2 08:00:00-08:02:00, p3 08:03:45-08:04:00, p5 08:08:00-08:08:00",
		},
		{
			name: "soonest in the area first, at most Max",
			now:  "08:03", cfg: Config{Max: 2},
			src: source(
				trip(t, "late", "bus-1", "p2@08:10", "p3@08:12", "p5@08:14"),
				trip(t, "soon", "bus-1", "p2@08:02", "p3@08:04", "p5@08:06"),
				trip(t, "mid", "tram-1", "p2@08:05", "p4@08:08", "p5@08:10"),
			),
			want: "soon: p2 08:00:00-08:02:00, p3 08:03:45-08:04:00, p5 08:06:00-08:06:00\n" +
				"mid: p2 08:03:00-08:05:00, p4 08:07:40-08:08:00, p5 08:10:00-08:10:00",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := c.area
			if a == nil {
				a = area
			}
			got := Build(c.src, Query{Now: clock(t, c.now), Area: a, Pole: pole, Mode: modeOf}, c.cfg)
			if s := show(got); s != c.want {
				t.Errorf("\n got  %s\n want %s", s, c.want)
			}
			for _, v := range got {
				for i, s := range v.Stops {
					if s.Depart.Before(s.Arrive) || (i > 0 && s.Arrive.Before(v.Stops[i-1].Depart)) {
						t.Errorf("%s: times run backwards at %s", v.Trip.TripID, s.StopID)
					}
				}
			}
		})
	}
}

// TestBuildFields: what a vehicle carries besides its path.
func TestBuildFields(t *testing.T) {
	d := trip(t, "T1", "tram-M10", "p2@08:02", "p3@08:04", "p5@08:08")
	for i := range d {
		d[i].DirectionID = 1
	}
	d[1].Delay, d[1].ArrivalDelay, d[1].Realtime = 60, 60, true // only the next stop has realtime
	got := Build(source(d), Query{Now: clock(t, "08:03"), Area: []string{"p3"}, Pole: pole, Mode: modeOf}, Config{})
	if len(got) != 1 {
		t.Fatalf("%d vehicles", len(got))
	}
	v := got[0]
	if v.Trip != (departures.TripKey{TripID: "T1", ServiceDate: day}) || v.RouteID != "tram-M10" || v.Mode != "tram" ||
		v.DirectionID != 1 || v.Headsign != "End" || !v.Realtime {
		t.Errorf("vehicle %+v", v)
	}
	if p, _ := pole("p3"); v.Stops[1].Point != p {
		t.Errorf("p3 at %v, want %v", v.Stops[1].Point, p)
	}
}

// TestBuildAfterMidnightAndDST: times are absolute, so service days past
// 24:00 and DST switches need nothing special; the dwell cap uses real
// durations.
func TestBuildAfterMidnightAndDST(t *testing.T) {
	night := departures.ServiceDay{Year: 2026, Month: time.March, Day: 28}
	mk := func(seq int32, pole, at string, last bool) departures.Departure {
		v, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		return departures.Departure{TripID: "N", ServiceDate: night, StopID: pole, StopSequence: seq, RouteID: "bus-N1", Scheduled: v.In(platform.Berlin), NoPickup: last}
	}
	// 25:59 and 27:00:20 of Saturday's service day: 01:59 CET and 03:00:20 CEST, 80 s apart.
	src := source([]departures.Departure{
		mk(1, "p2", "2026-03-29T01:59:00+01:00", false),
		mk(2, "p3", "2026-03-29T03:00:20+02:00", false),
		mk(3, "p5", "2026-03-29T03:05:00+02:00", true),
	})
	now, _ := time.Parse(time.RFC3339, "2026-03-29T03:00:00+02:00")
	got := show(Build(src, Query{Now: now, Area: []string{"p3"}, Pole: pole, Mode: modeOf}, Config{}))
	want := "N: p2 01:57:00-01:59:00, p3 03:00:05-03:00:20, p5 03:05:00-03:05:00"
	if got != want {
		t.Errorf("\n got  %s\n want %s", got, want)
	}
}
