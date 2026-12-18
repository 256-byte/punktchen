package transit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/256-byte/punktchen/backend/gen/openapi"
	"github.com/256-byte/punktchen/backend/internal/layer"
	"github.com/256-byte/punktchen/backend/internal/transit/departures"
	"github.com/256-byte/punktchen/backend/internal/transit/static/statictest"
	"github.com/256-byte/punktchen/backend/internal/transit/vehicles"
)

func vehiclesNearby(t *testing.T, p *VehiclesProvider, lat, lng float64) (*openapi.VehiclesLayer, uint64) {
	t.Helper()
	// The request radius does not change the vehicles' area (1 km).
	res, err := p.Nearby(context.Background(), layer.NearbyQuery{Center: layer.Location{Lat: lat, Lng: lng}, RadiusMeters: 100})
	if err != nil {
		t.Fatal(err)
	}
	vl, ok := res.Payload.(*openapi.VehiclesLayer)
	if !ok {
		t.Fatalf("payload %T", res.Payload)
	}
	return vl, res.Version
}

// TestVehiclesProviderWeddingGolden is the PLAN 11.2 criterion on the real
// Wedding subset, Tuesday 2026-11-10 17:00 (timetable only, like the transit
// golden): the API payload compared with
// testdata/vehicles-wedding-1km.golden.json (-update rewrites it), its
// version, line data and size.
func TestVehiclesProviderWeddingGolden(t *testing.T) {
	pool := statictest.NewDB(t)
	zip := filepath.Join("..", "..", "testdata", "gtfs", "vbb-wedding-800m.zip")
	statictest.LoadZip(t, pool, zip)
	now := at(t, "2026-11-10T17:00:00+01:00")
	b := snapshotAt(t, pool, now)
	snaps := &swapSnapshots{b}
	tp := NewProvider(pool, snaps)
	p := NewVehiclesProvider(pool, tp)

	if info := p.Info(); info.ID != "vehicles" || len(info.Attribution) != 1 {
		t.Errorf("info %+v", info)
	}
	vl, version := vehiclesNearby(t, p, 52.5427, 13.3660)
	golden(t, "vehicles-wedding-1km.golden.json", vl)
	if version != b.Current().Version || p.Version() != version || p.Health().Status != tp.Health().Status {
		t.Errorf("version %d / %d, snapshot %d; health %+v vs %+v", version, p.Version(), b.Current().Version, p.Health(), tp.Health())
	}
	if len(vl.Features) == 0 || len(vl.Features) > 40 {
		t.Fatalf("%d vehicles", len(vl.Features))
	}
	var colored, stops int
	for _, v := range vl.Features {
		if strings.HasSuffix(v.Headsign, " (Berlin)") {
			t.Errorf("vehicle %s: headsign %q keeps the locality suffix (DATA_MODEL §7 #3)", v.Id, v.Headsign)
		}
		if v.Line == "" || v.Mode == openapi.ModeOther || v.Source != openapi.VehicleSourceScheduled {
			t.Errorf("vehicle %s: line %q, mode %s, source %s", v.Id, v.Line, v.Mode, v.Source)
		}
		if v.Color != nil {
			colored++
		}
		stops += len(v.Path)
		for i, s := range v.Path {
			if s.Depart.Before(s.Arrive) || (i > 0 && s.Arrive.Before(v.Path[i-1].Depart)) {
				t.Errorf("vehicle %s: times run backwards at %s", v.Id, s.StopId)
			}
			if s.Arrive.Location().String() != "Europe/Berlin" {
				t.Errorf("times in %v, want Europe/Berlin", s.Arrive.Location())
			}
		}
	}
	body, err := json.Marshal(vl)
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write(body)
	_ = w.Close()
	t.Logf("%d vehicles (%d with colour), %d path stops, %d bytes JSON, %d gzipped", len(vl.Features), colored, stops, len(body), gz.Len())

	// Same snapshot, same answer: no clock in the payload (cache, ETag).
	again, _ := vehiclesNearby(t, p, 52.5427, 13.3660)
	if b2, _ := json.Marshal(again); string(b2) != string(body) {
		t.Error("two answers from one snapshot differ")
	}

	// A new import: routes and poles are loaded again for the new schedule.
	before := p.static.scheduleID
	statictest.LoadZip(t, pool, zip)
	snaps.b = snapshotAt(t, pool, now)
	if after, _ := vehiclesNearby(t, p, 52.5427, 13.3660); len(after.Features) != len(vl.Features) {
		t.Errorf("after the import %d vehicles, before %d", len(after.Features), len(vl.Features))
	}
	if p.static.scheduleID == before || p.static.scheduleID != snaps.Current().ScheduleID {
		t.Errorf("static data of schedule %d, snapshot %d (before %d)", p.static.scheduleID, snaps.Current().ScheduleID, before)
	}
}

// swapSnapshots serves the current snapshot of a builder that a test can
// replace.
type swapSnapshots struct{ b *departures.Builder }

func (s *swapSnapshots) Current() *departures.Snapshot { return s.b.Current() }

type noSnapshots struct{}

func (noSnapshots) Current() *departures.Snapshot { return nil }

func TestVehiclesProviderNoSnapshot(t *testing.T) {
	p := NewVehiclesProvider(nil, NewProvider(nil, noSnapshots{}, WithClock(time.Now)))
	if _, err := p.Nearby(context.Background(), layer.NearbyQuery{}); err != ErrNoDepartures {
		t.Errorf("err %v, want ErrNoDepartures", err)
	}
	if h := p.Health(); h.Status != layer.StatusDown || p.Version() != 0 {
		t.Errorf("health %+v, version %d", h, p.Version())
	}
}

// decodePolyline reads encodePolyline's format (tests only).
func decodePolyline(t *testing.T, s string) []vehicles.Point {
	t.Helper()
	var out []vehicles.Point
	var lat, lon int64
	for i := 0; i < len(s); {
		var v [2]int64
		for k := range v {
			var r uint64
			for shift := 0; ; shift += 5 {
				if i >= len(s) {
					t.Fatalf("truncated polyline %q", s)
				}
				b := uint64(s[i]) - 63
				i++
				r |= (b & 0x1f) << shift
				if b < 0x20 {
					break
				}
			}
			if r&1 == 1 {
				v[k] = ^int64(r >> 1)
			} else {
				v[k] = int64(r >> 1)
			}
		}
		lat, lon = lat+v[0], lon+v[1]
		out = append(out, vehicles.Point{Lat: float64(lat) / 1e5, Lon: float64(lon) / 1e5})
	}
	return out
}

// TestVehiclesProviderWays is PLAN 11.5's criterion on the real Wedding
// subset: the legs follow the trips' shapes from stop to stop, and a trip
// without a shape goes in straight lines.
func TestVehiclesProviderWays(t *testing.T) {
	pool := statictest.NewDB(t)
	statictest.LoadZip(t, pool, filepath.Join("..", "..", "testdata", "gtfs", "vbb-wedding-800m.zip"))
	b := snapshotAt(t, pool, at(t, "2026-11-10T17:00:00+01:00"))
	vl, _ := vehiclesNearby(t, NewVehiclesProvider(pool, NewProvider(pool, b)), 52.5427, 13.3660)

	var legs, bent int
	for _, v := range vl.Features {
		for i, s := range v.Path[:len(v.Path)-1] {
			legs++
			if s.Line == nil {
				t.Errorf("%s %s: leg from %s without a line", v.Line, v.Id, s.StopId)
				continue
			}
			pts := decodePolyline(t, *s.Line)
			next := v.Path[i+1]
			first, last := pts[0], pts[len(pts)-1]
			if !samePoint(first, s.Location) || !samePoint(last, next.Location) {
				t.Errorf("%s %s: line from %v to %v, stops at %v and %v", v.Line, v.Id, first, last, s.Location, next.Location)
			}
			var along float64
			for k := 1; k < len(pts); k++ {
				along += distanceMeters(pts[k-1], pts[k])
			}
			if straight := distanceMeters(first, last); along > 3*straight+500 {
				t.Errorf("%s %s: line %.0f m for %.0f m between the stops", v.Line, v.Id, along, straight)
			}
			if len(pts) > 2 {
				bent++
			}
		}
	}
	t.Logf("%d legs, %d with points between the stops", legs, bent)
	if bent < legs/3 {
		t.Errorf("only %d of %d legs bend: not following the streets?", bent, legs)
	}

	// Fallback: the same trip without a shape goes straight.
	trip := vl.Features[0].TripId
	if _, err := pool.Exec(context.Background(), `UPDATE gtfs.trips SET shape_id = NULL WHERE trip_id = $1`, trip); err != nil {
		t.Fatal(err)
	}
	again, _ := vehiclesNearby(t, NewVehiclesProvider(pool, NewProvider(pool, b)), 52.5427, 13.3660)
	for _, v := range again.Features {
		for _, s := range v.Path {
			if (v.TripId == trip) != (s.Line == nil) && s != v.Path[len(v.Path)-1] {
				t.Errorf("trip %s (shapeless: %v): leg from %s line %v", v.TripId, v.TripId == trip, s.StopId, s.Line != nil)
			}
		}
	}
}

func samePoint(p vehicles.Point, l openapi.LatLng) bool {
	return math.Abs(p.Lat-l.Lat) < 1e-5 && math.Abs(p.Lon-l.Lng) < 1e-5
}
