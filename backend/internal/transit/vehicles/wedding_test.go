package vehicles

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/256-byte/punktchen/backend/internal/platform"
	"github.com/256-byte/punktchen/backend/internal/transit/departures"
	"github.com/256-byte/punktchen/backend/internal/transit/realtime"
	"github.com/256-byte/punktchen/backend/internal/transit/static/statictest"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// TestBuildWeddingGolden is the PLAN 11.1 criterion on real data: the
// vehicles approaching the poles within 1 km of U Wedding, from the Wedding
// subset schedule merged with the feed recorded for it (Monday 2026-11-09
// 00:00:36 Berlin), compared with testdata/wedding-1km.golden.txt. Run with
// -update to rewrite it. Integration test: needs Docker.
func TestBuildWeddingGolden(t *testing.T) {
	pool := statictest.NewDB(t)
	statictest.LoadZip(t, pool, filepath.Join("..", "..", "..", "testdata", "gtfs", "vbb-wedding-800m.zip"))
	body, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "gtfsrt", "vbb-20261108T230040Z-wedding.pb"))
	if err != nil {
		t.Fatal(err)
	}
	st, _, err := realtime.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	now := st.FeedTime
	b := departures.NewBuilder(departures.BuilderConfig{
		Now: func() time.Time { return now },
		Realtime: func(deps []departures.Departure, _ time.Time) ([]departures.Departure, time.Time) {
			m, _ := realtime.Merge(deps, st)
			return m, st.FeedTime
		},
	}, departures.NewLoader(pool), nil, slog.New(slog.DiscardHandler))
	snap, err := b.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	poles, names := loadPoles(t, pool)
	modes := loadModes(t, pool)
	center := Point{Lat: 52.5427, Lon: 13.3660}
	var area []string
	for id, p := range poles {
		if meters(center, p) <= 1000 {
			area = append(area, id)
		}
	}
	vs := Build(snap, Query{
		Now:  now,
		Area: area,
		Pole: func(id string) (Point, bool) { p, ok := poles[id]; return p, ok },
		Mode: func(route string) string { return modes[route] },
	}, Config{})

	var out strings.Builder
	fmt.Fprintf(&out, "now %s, %d poles within 1 km, %d vehicles\n", now.In(platform.Berlin).Format(time.RFC3339), len(area), len(vs))
	realtimeCount := 0
	for _, v := range vs {
		rt := "timetable"
		if v.Realtime {
			rt = "realtime"
			realtimeCount++
		}
		fmt.Fprintf(&out, "\n%s %s → %s (trip %s, %s)\n", v.Mode, routeName(t, pool, v.RouteID), v.Headsign, v.Trip.TripID, rt)
		for _, s := range v.Stops {
			fmt.Fprintf(&out, "  %s–%s %s\n", s.Arrive.Format(time.TimeOnly), s.Depart.Format(time.TimeOnly), names[s.StopID])
		}
		for i, s := range v.Stops {
			if s.Depart.Before(s.Arrive) || (i > 0 && s.Arrive.Before(v.Stops[i-1].Depart)) {
				t.Errorf("trip %s: times run backwards at %s", v.Trip.TripID, s.StopID)
			}
		}
	}
	if len(vs) == 0 || realtimeCount == 0 {
		t.Fatalf("%d vehicles, %d with realtime", len(vs), realtimeCount)
	}
	t.Logf("%d vehicles (%d realtime) for %d poles", len(vs), realtimeCount, len(area))

	got := []byte(out.String())
	path := filepath.Join("testdata", "wedding-1km.golden.txt")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file; inspect with -update and git diff", path)
	}
}

func loadPoles(t *testing.T, pool *pgxpool.Pool) (map[string]Point, map[string]string) {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT stop_id, stop_name, stop_lat, stop_lon FROM gtfs.stops WHERE in_scope AND coalesce(location_type, 0) = 0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	poles, names := map[string]Point{}, map[string]string{}
	for rows.Next() {
		var id, name string
		var p Point
		if err := rows.Scan(&id, &name, &p.Lat, &p.Lon); err != nil {
			t.Fatal(err)
		}
		poles[id], names[id] = p, name
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return poles, names
}

func loadModes(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT DISTINCT route_id, mode FROM gtfs.pole_directions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var id, mode string
		if err := rows.Scan(&id, &mode); err != nil {
			t.Fatal(err)
		}
		m[id] = mode
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return m
}

func routeName(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var name string
	if err := pool.QueryRow(context.Background(), `SELECT coalesce(route_short_name, '') FROM gtfs.routes WHERE route_id = $1`, id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}
