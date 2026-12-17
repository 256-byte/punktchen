package transit

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/256-byte/punktchen/backend/gen/openapi"
	"github.com/256-byte/punktchen/backend/gen/queries"
	"github.com/256-byte/punktchen/backend/internal/layer"
	"github.com/256-byte/punktchen/backend/internal/transit/vehicles"
)

// Vehicles layer metadata (/v1/layers, ADR-0011).
const (
	VehiclesLayerID   = "vehicles"
	VehiclesLayerName = "Vehicles (estimated positions)"
)

// DefaultVehiclesRadius: vehicles approaching the poles this far from the
// request's cell centre (ADR-0011, user decision 2026-12-17).
const DefaultVehiclesRadius = 1000.0

// VehiclesProvider is the vehicles layer: estimated positions of the vehicles
// approaching the area, as timed paths (ARCHITECTURE §3.9). It reads the
// same snapshots as the transit layer, so it has the same version and
// health; routes and pole coordinates are loaded once per schedule.
type VehiclesProvider struct {
	pool    *pgxpool.Pool
	transit *Provider // snapshots, version and health
	radius  float64
	cfg     vehicles.Config

	mu     sync.Mutex
	static *vehicleStatic
}

// vehicleStatic is what the vehicles need from the schedule besides the
// snapshot. Immutable once loaded.
type vehicleStatic struct {
	scheduleID int64
	poles      map[string]vehicles.Point
	routes     map[string]vehicleRoute
}

type vehicleRoute struct {
	line  string
	mode  openapi.Mode
	color *string
}

var _ layer.Provider = (*VehiclesProvider)(nil)

// VehiclesOption configures a VehiclesProvider.
type VehiclesOption func(*VehiclesProvider)

// WithVehiclesConfig replaces the selection and dwell configuration.
func WithVehiclesConfig(c vehicles.Config) VehiclesOption {
	return func(p *VehiclesProvider) { p.cfg = c }
}

// NewVehiclesProvider returns the vehicles layer over the transit layer's
// snapshots.
func NewVehiclesProvider(pool *pgxpool.Pool, transit *Provider, opts ...VehiclesOption) *VehiclesProvider {
	p := &VehiclesProvider{pool: pool, transit: transit, radius: DefaultVehiclesRadius}
	for _, o := range opts {
		o(p)
	}
	return p
}

// Info describes the layer.
func (p *VehiclesProvider) Info() layer.Info {
	return layer.Info{ID: VehiclesLayerID, Name: VehiclesLayerName, Attribution: []string{Attribution}}
}

// Version is the transit snapshot's version: vehicle paths change exactly
// when the departures do.
func (p *VehiclesProvider) Version() uint64 { return p.transit.Version() }

// Health is the transit layer's.
func (p *VehiclesProvider) Health() layer.Health { return p.transit.Health() }

// Nearby returns the vehicles approaching the poles within the layer's
// radius (not the request's) of the centre. Payload: *openapi.VehiclesLayer.
func (p *VehiclesProvider) Nearby(ctx context.Context, q layer.NearbyQuery) (layer.Result, error) {
	s := p.transit.snaps.Current()
	if s == nil {
		return layer.Result{}, ErrNoDepartures
	}
	st, err := p.staticFor(ctx, s.ScheduleID)
	if err != nil {
		return layer.Result{}, err
	}
	center := vehicles.Point{Lat: q.Center.Lat, Lon: q.Center.Lng}
	var area []string
	for id, pt := range st.poles {
		if distanceMeters(center, pt) <= p.radius {
			area = append(area, id)
		}
	}
	vs := vehicles.Build(s, vehicles.Query{
		// The snapshot's time, not the clock: the answer depends only on the
		// snapshot version, like the transit layer's (cache and ETag).
		Now:  s.GeneratedAt,
		Area: area,
		Pole: func(id string) (vehicles.Point, bool) { pt, ok := st.poles[id]; return pt, ok },
		Mode: func(route string) string { return string(st.route(route).mode) },
	}, p.cfg)

	features := make([]openapi.Vehicle, 0, len(vs))
	for _, v := range vs {
		r := st.route(v.RouteID)
		f := openapi.Vehicle{
			Id:          v.Trip.ServiceDate.String() + "/" + v.Trip.TripID,
			TripId:      v.Trip.TripID,
			ServiceDate: openapi_types.Date{Time: time.Date(v.Trip.ServiceDate.Year, v.Trip.ServiceDate.Month, v.Trip.ServiceDate.Day, 0, 0, 0, 0, time.UTC)},
			Line:        r.line,
			Mode:        r.mode,
			Color:       r.color,
			Headsign:    displayName(v.Headsign),
			Source:      openapi.VehicleSourceScheduled,
			Path:        make([]openapi.PathStop, len(v.Stops)),
		}
		if v.Realtime {
			f.Source = openapi.VehicleSourceRealtime
		}
		for i, stop := range v.Stops {
			f.Path[i] = openapi.PathStop{
				StopId:   stop.StopID,
				Location: openapi.LatLng{Lat: stop.Lat, Lng: stop.Lon},
				Arrive:   stop.Arrive,
				Depart:   stop.Depart,
			}
		}
		features = append(features, f)
	}
	return layer.Result{
		Version: s.Version,
		Payload: &openapi.VehiclesLayer{Layer: openapi.VehiclesLayerLayerVehicles, Features: features},
	}, nil
}

func (st *vehicleStatic) route(id string) vehicleRoute {
	if r, ok := st.routes[id]; ok {
		return r
	}
	return vehicleRoute{mode: openapi.ModeOther}
}

// staticFor returns routes and poles of the live schedule, loading them
// when the snapshot's schedule differs from the loaded one. Right after an
// import the snapshot can still be on the old schedule for a moment; then
// the new static data is used (a pole that is gone is left out of a path).
func (p *VehiclesProvider) staticFor(ctx context.Context, scheduleID int64) (*vehicleStatic, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.static != nil && p.static.scheduleID == scheduleID {
		return p.static, nil
	}
	st, err := p.loadStatic(ctx)
	if err != nil {
		if p.static != nil {
			return p.static, nil // keep serving; the next request tries again
		}
		return nil, err
	}
	p.static = st
	return st, nil
}

func (p *VehiclesProvider) loadStatic(ctx context.Context) (*vehicleStatic, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := queries.New(tx)
	id, err := q.LiveScheduleID(ctx)
	if err != nil {
		return nil, fmt.Errorf("vehicles: schedule id: %w", err)
	}
	routes, err := q.VehicleRoutes(ctx)
	if err != nil {
		return nil, fmt.Errorf("vehicles: routes: %w", err)
	}
	poles, err := q.ScopePoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("vehicles: poles: %w", err)
	}
	st := &vehicleStatic{scheduleID: id, poles: make(map[string]vehicles.Point, len(poles)), routes: make(map[string]vehicleRoute, len(routes))}
	for _, r := range routes {
		mode := modeOf(int(r.RouteType))
		st.routes[r.RouteID] = vehicleRoute{line: r.Line, mode: mode, color: lineColor(r.RouteColor, r.AgencyID, r.Line, mode)}
	}
	for _, r := range poles {
		st.poles[r.StopID] = vehicles.Point{Lat: r.Lat, Lon: r.Lng}
	}
	return st, nil
}

// distanceMeters: equirectangular, exact enough within a few kilometres.
func distanceMeters(a, b vehicles.Point) float64 {
	k := math.Cos((a.Lat + b.Lat) / 2 * math.Pi / 180)
	return math.Hypot((a.Lat-b.Lat)*111_320, (a.Lon-b.Lon)*111_320*k)
}
