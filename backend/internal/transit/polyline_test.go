package transit

import (
	"testing"

	"github.com/256-byte/punktchen/backend/internal/transit/vehicles"
)

func TestEncodePolyline(t *testing.T) {
	// The example of Google's format description.
	pts := []vehicles.Point{{Lat: 38.5, Lon: -120.2}, {Lat: 40.7, Lon: -120.95}, {Lat: 43.252, Lon: -126.453}}
	if got, want := encodePolyline(pts), "_p~iF~ps|U_ulLnnqC_mqNvxq`@"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := encodePolyline(nil); got != "" {
		t.Errorf("empty: %q", got)
	}
}
