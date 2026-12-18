package vehicles

import (
	"math"
)

// Shape is the line a trip follows (GTFS shapes.txt, simplified on import,
// task 11.5) with the distance of every point from its start.
type Shape struct {
	pts []Point
	xy  [][2]float64 // metres on a local flat projection
	cum []float64    // metres from the first point
	k   float64      // metres per degree of longitude at the shape's latitude
}

const metersPerDegree = 111_320.0

// NewShape returns the shape through the points, nil if it has fewer than
// two or the arrays differ in length.
func NewShape(lats, lons []float64) *Shape {
	if len(lats) < 2 || len(lats) != len(lons) {
		return nil
	}
	s := &Shape{
		pts: make([]Point, len(lats)),
		xy:  make([][2]float64, len(lats)),
		cum: make([]float64, len(lats)),
		k:   metersPerDegree * math.Cos(lats[0]*math.Pi/180),
	}
	for i := range lats {
		s.pts[i] = Point{Lat: lats[i], Lon: lons[i]}
		s.xy[i] = s.flat(s.pts[i])
		if i > 0 {
			s.cum[i] = s.cum[i-1] + math.Hypot(s.xy[i][0]-s.xy[i-1][0], s.xy[i][1]-s.xy[i-1][1])
		}
	}
	return s
}

func (s *Shape) flat(p Point) [2]float64 {
	return [2]float64{p.Lon * s.k, p.Lat * metersPerDegree}
}

// Length in metres.
func (s *Shape) Length() float64 { return s.cum[len(s.cum)-1] }

// Locating stops on the shape (DATA_MODEL §7 #36): poles lie a few metres
// from their line, but a line can pass the same place twice (ring, loops,
// a street served in both directions), so the nearest point is not enough.
const (
	// MaxOffLine: a pole farther from the line has no place on it.
	MaxOffLine = 100.0
	// closeEnough: a match this near ends the search once the line has
	// gone searchAhead metres beyond it without coming closer.
	closeEnough = 25.0
	searchAhead = 1000.0
	// MaxEndGap: a trip's first (last) stop farther than MaxOffLine from the
	// line still takes its start (end) when that point is this near: shape
	// ends lie up to ~200 m from the end stops (DATA_MODEL §7 #36).
	MaxEndGap = 300.0
)

// Locate returns, for each stop in travel order, its distance along the
// shape: searched forward from the previous stop's place (sequential
// projection), so a later pass of a loop is not taken for an earlier one.
// A stop farther than MaxOffLine from the line gets NaN and does not move
// the search on, except the first and last stop near the line's ends
// (MaxEndGap).
func (s *Shape) Locate(stops []Point) []float64 {
	out := make([]float64, len(stops))
	seg, from := 0, 0.0 // where the search starts: segment and distance along
	for i, p := range stops {
		q := s.flat(p)
		bestDist, bestAlong, bestSeg := math.Inf(1), 0.0, seg
		for j := seg; j+1 < len(s.pts); j++ {
			if bestDist <= closeEnough && s.cum[j]-bestAlong > searchAhead {
				break
			}
			along, dist := s.project(j, q)
			if along < from {
				along = from // the part of this segment behind the last stop
				dist = s.distanceAt(j, along, q)
			}
			if dist < bestDist {
				bestDist, bestAlong, bestSeg = dist, along, j
			}
		}
		if bestDist > MaxOffLine {
			switch {
			case i == 0 && s.gap(q, 0) <= MaxEndGap:
				bestAlong, bestSeg = 0, 0
			case i == len(stops)-1 && s.gap(q, len(s.pts)-1) <= MaxEndGap:
				bestAlong, bestSeg = s.Length(), len(s.pts)-2
			default:
				out[i] = math.NaN()
				continue
			}
		}
		out[i] = bestAlong
		seg, from = bestSeg, bestAlong
	}
	return out
}

// gap: metres from q to point i of the shape.
func (s *Shape) gap(q [2]float64, i int) float64 {
	return math.Hypot(q[0]-s.xy[i][0], q[1]-s.xy[i][1])
}

// project returns the nearest point of segment j to q: its distance along
// the shape and its distance from q.
func (s *Shape) project(j int, q [2]float64) (along, dist float64) {
	a, b := s.xy[j], s.xy[j+1]
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = math.Max(0, math.Min(1, ((q[0]-a[0])*dx+(q[1]-a[1])*dy)/l2))
	}
	x, y := a[0]+t*dx, a[1]+t*dy
	return s.cum[j] + t*(s.cum[j+1]-s.cum[j]), math.Hypot(q[0]-x, q[1]-y)
}

// distanceAt: from q to the point of segment j at distance along.
func (s *Shape) distanceAt(j int, along float64, q [2]float64) float64 {
	a, b := s.xy[j], s.xy[j+1]
	t := 0.0
	if l := s.cum[j+1] - s.cum[j]; l > 0 {
		t = (along - s.cum[j]) / l
	}
	return math.Hypot(q[0]-(a[0]+t*(b[0]-a[0])), q[1]-(a[1]+t*(b[1]-a[1])))
}

// Way returns the line from stop a to stop b: a, the shape's points between
// their places (distances along, from Locate), b. Nil when it is not known,
// so the vehicle goes straight: a place is NaN, b is not after a, or the way
// is implausibly long for the distance (more than 3 × the straight line +
// 500 m, e.g. a wrong place on a loop).
func (s *Shape) Way(a, b Point, from, to float64) []Point {
	if math.IsNaN(from) || math.IsNaN(to) || to <= from {
		return nil
	}
	straight := math.Hypot((b.Lon-a.Lon)*s.k, (b.Lat-a.Lat)*metersPerDegree)
	if to-from > 3*straight+500 {
		return nil
	}
	out := []Point{a}
	for i, c := range s.cum {
		if c > from && c < to {
			out = append(out, s.pts[i])
		}
	}
	return append(out, b)
}
