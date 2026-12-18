package vehicles

import (
	"math"
	"testing"
)

// xy is a point x metres east and y metres north of 52.5, 13.4.
func xy(x, y float64) Point {
	return Point{Lat: 52.5 + y/metersPerDegree, Lon: 13.4 + x/(metersPerDegree*math.Cos(52.5*math.Pi/180))}
}

func shapeOf(pts ...Point) *Shape {
	lats, lons := make([]float64, len(pts)), make([]float64, len(pts))
	for i, p := range pts {
		lats[i], lons[i] = p.Lat, p.Lon
	}
	return NewShape(lats, lons)
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.5 }

func TestNewShape(t *testing.T) {
	if NewShape([]float64{1}, []float64{1}) != nil || NewShape([]float64{1, 2}, []float64{1}) != nil {
		t.Error("shape from fewer than 2 points or unequal arrays")
	}
	s := shapeOf(xy(0, 0), xy(300, 0), xy(300, 400))
	if !near(s.Length(), 700) {
		t.Errorf("length %.1f, want 700", s.Length())
	}
}

func TestLocate(t *testing.T) {
	t.Run("along a straight line, poles beside it", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(1000, 0))
		got := s.Locate([]Point{xy(0, 3), xy(500, -4), xy(1000, 2)})
		for i, want := range []float64{0, 500, 1000} {
			if !near(got[i], want) {
				t.Errorf("stop %d at %.1f, want %.0f", i, got[i], want)
			}
		}
	})

	// A street served both ways: out along y=0, back along y=10; the poles
	// of the way back sit on its side (y=13), the outbound ones at y=-3.
	t.Run("the way back is not taken for the way out", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(1000, 0), xy(1000, 10), xy(0, 10))
		got := s.Locate([]Point{xy(200, -3), xy(800, -3), xy(800, 13), xy(200, 13)})
		for i, want := range []float64{200, 800, 1210, 1810} {
			if !near(got[i], want) {
				t.Errorf("stop %d at %.1f, want %.0f", i, got[i], want)
			}
		}
	})

	t.Run("a ring ends where it started, at the end of the line", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(500, 0), xy(500, 500), xy(0, 500), xy(0, 0))
		got := s.Locate([]Point{xy(-3, 0), xy(500, 250), xy(-3, 0)})
		for i, want := range []float64{0, 750, 2000} {
			if !near(got[i], want) {
				t.Errorf("stop %d at %.1f, want %.0f", i, got[i], want)
			}
		}
	})

	t.Run("a close first pass wins over a closer one much later", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(2000, 0), xy(2000, 12), xy(0, 12))
		if got := s.Locate([]Point{xy(500, 10)}); !near(got[0], 500) {
			t.Errorf("at %.1f, want 500 (first pass)", got[0])
		}
	})

	t.Run("a pole far from the line has no place and does not move the search", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(1000, 0))
		got := s.Locate([]Point{xy(100, 0), xy(900, 400), xy(300, 0)})
		if !near(got[0], 100) || !math.IsNaN(got[1]) || !near(got[2], 300) {
			t.Errorf("places %v, want 100, NaN, 300", got)
		}
	})

	t.Run("end stops off the line take its ends when near them", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(1000, 0))
		got := s.Locate([]Point{xy(-150, 120), xy(500, 0), xy(1150, -120)})
		if !near(got[0], 0) || !near(got[2], 1000) {
			t.Errorf("places %v, want 0, 500, 1000", got)
		}
		// Too far from the end, or not an end stop: no place.
		got = s.Locate([]Point{xy(-300, 200), xy(500, 150), xy(500, 0)})
		if !math.IsNaN(got[0]) || !math.IsNaN(got[1]) {
			t.Errorf("places %v, want NaN, NaN, 500", got)
		}
	})

	t.Run("never behind the previous stop", func(t *testing.T) {
		s := shapeOf(xy(0, 0), xy(1000, 0))
		got := s.Locate([]Point{xy(600, 0), xy(560, 5), xy(300, 0)})
		if !near(got[1], 600) {
			t.Errorf("second stop at %.1f, want 600 (clamped to the first)", got[1])
		}
		// 300 m behind: farther than MaxOffLine from the line ahead.
		if !math.IsNaN(got[2]) {
			t.Errorf("third stop at %.1f, want NaN", got[2])
		}
	})
}

func TestWay(t *testing.T) {
	// An L: east 300 m, then north 400 m, a kink at 150 m.
	s := shapeOf(xy(0, 0), xy(150, 1), xy(300, 0), xy(300, 400))
	a, b := xy(100, -3), xy(303, 200)
	from, to := 100.0, s.Length()-200
	way := s.Way(a, b, from, to)
	if len(way) != 4 || way[0] != a || way[1] != xy(150, 1) || way[2] != xy(300, 0) || way[3] != b {
		t.Errorf("way %v", way)
	}
	for name, w := range map[string][]Point{
		"unknown place": s.Way(a, b, math.NaN(), to),
		"backwards":     s.Way(a, b, to, from),
		"same place":    s.Way(a, b, from, from),
		// 3 km along the line for 30 m apart: a wrong place, go straight.
		"detour": shapeOf(xy(0, 0), xy(1500, 0), xy(1500, 30), xy(0, 30)).Way(xy(0, 0), xy(0, 30), 0, 3030),
	} {
		if w != nil {
			t.Errorf("%s: way %v, want nil (straight)", name, w)
		}
	}
	// Neighbouring stops on one segment: just the two stops.
	if w := s.Way(a, b, 100, 120); len(w) != 2 {
		t.Errorf("way within a segment: %v", w)
	}
}
