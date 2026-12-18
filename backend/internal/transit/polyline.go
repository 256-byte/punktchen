package transit

import (
	"math"
	"strings"

	"github.com/256-byte/punktchen/backend/internal/transit/vehicles"
)

// encodePolyline writes points in Google's encoded polyline format with
// precision 5 (about 1 m), latitude first: the `line` of a vehicle path
// stop (api/openapi.yaml PathStop, task 11.5).
func encodePolyline(pts []vehicles.Point) string {
	var b strings.Builder
	var lastLat, lastLon int64
	for _, p := range pts {
		lat, lon := int64(math.Round(p.Lat*1e5)), int64(math.Round(p.Lon*1e5))
		encodeValue(&b, lat-lastLat)
		encodeValue(&b, lon-lastLon)
		lastLat, lastLon = lat, lon
	}
	return b.String()
}

func encodeValue(b *strings.Builder, v int64) {
	u := uint64(v) << 1
	if v < 0 {
		u = ^u
	}
	for u >= 0x20 {
		b.WriteByte(byte((0x20 | (u & 0x1f)) + 63))
		u >>= 5
	}
	b.WriteByte(byte(u + 63))
}
