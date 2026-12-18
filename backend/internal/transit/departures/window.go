package departures

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/256-byte/punktchen/backend/gen/queries"
	"github.com/256-byte/punktchen/backend/internal/platform"
)

// NoDirection is Departure.DirectionID when the feed has no direction_id
// (never in VBB data, DATA_MODEL §7 #8).
const NoDirection int16 = -1

// Departure is one scheduled stop of a trip at an in-scope pole: where it
// leaves, and when it arrives. Departure boards use the boardable ones only
// (Boardable); vehicle paths use all of them (task 11.1).
type Departure struct {
	TripID       string
	ServiceDate  ServiceDay // with TripID: the trip instance realtime refers to
	StopID       string
	StopSequence int32
	RouteID      string
	DirectionID  int16
	// Headsign is the direction key (trip headsign, else the last stop's
	// name), the same as pole_directions.headsign.
	Headsign string
	// StopHeadsign is what the vehicle shows at this stop; "" if none.
	StopHeadsign string
	Scheduled    time.Time // departure, in Europe/Berlin
	// Arrival is the scheduled arrival; zero means the same as Scheduled
	// (most stops: DATA_MODEL §7 #37).
	Arrival time.Time
	// NoPickup: nobody boards here, the trip's last stop or pickup_type 1.
	// Not a departure for a board, but a stop of the vehicle's path.
	NoPickup bool

	// Realtime, set by realtime.Merge (task 4.3); zero values: schedule only.
	Delay        int32 // seconds against Scheduled, valid if Realtime
	ArrivalDelay int32 // seconds against ScheduledArrival, valid if Realtime
	Realtime     bool  // predicted from GTFS-RT (an event with a delay, own or propagated)
	Cancelled    bool  // the trip does not run (TripUpdate CANCELED)
}

// Boardable: a departure board lists it (people can get on and the vehicle
// goes on from here).
func (d Departure) Boardable() bool { return !d.NoPickup }

// Predicted is when the vehicle leaves: Scheduled plus the realtime delay,
// else Scheduled.
func (d Departure) Predicted() time.Time {
	if !d.Realtime {
		return d.Scheduled
	}
	return d.Scheduled.Add(time.Duration(d.Delay) * time.Second)
}

// ScheduledArrival is when the vehicle is due at the stop by the timetable.
func (d Departure) ScheduledArrival() time.Time {
	if d.Arrival.IsZero() {
		return d.Scheduled
	}
	return d.Arrival
}

// PredictedArrival is ScheduledArrival plus the realtime arrival delay, else
// ScheduledArrival.
func (d Departure) PredictedArrival() time.Time {
	if !d.Realtime {
		return d.ScheduledArrival()
	}
	return d.ScheduledArrival().Add(time.Duration(d.ArrivalDelay) * time.Second)
}

// Window holds the stop times (Departure) of a time window.
type Window struct {
	From, To time.Time // half-open: From ≤ Scheduled < To
	// ScheduleID identifies the schedule the departures come from; it
	// changes with every import (and then the window must be reloaded).
	ScheduleID int64
	// Departures sorted by Scheduled, then StopID, then TripID.
	Departures []Departure
}

// ErrNoSchedule: there is no live schedule yet (before the first import).
var ErrNoSchedule = errors.New("departures: no live schedule")

// errScheduleChanged: an import swapped the schedule during a load.
var errScheduleChanged = errors.New("departures: schedule changed during load")

// maxLoadAttempts bounds retries when imports swap the schedule mid-load.
const maxLoadAttempts = 3

// Loader reads scheduled departures from the live schedule.
type Loader struct {
	pool *pgxpool.Pool
	loc  *time.Location
}

// NewLoader returns a Loader for the VBB schedule (Europe/Berlin).
func NewLoader(pool *pgxpool.Pool) *Loader {
	return &Loader{pool: pool, loc: platform.Berlin}
}

// Load returns all stop times departing at from ≤ time < to, boardable or not. Windows of any length
// work; adjacent windows never share a departure, so a caller can extend a
// window by loading only the new part.
//
// Every service day that reaches the window is asked separately (yesterday's
// trips after midnight, tomorrow's from its start). All of it comes from one
// schedule: if an import swaps the schedule meanwhile, Load starts over.
func (l *Loader) Load(ctx context.Context, from, to time.Time) (*Window, error) {
	if !from.Before(to) {
		return nil, fmt.Errorf("departures: empty window [%s, %s)", from, to)
	}
	for attempt := 1; ; attempt++ {
		w, err := l.load(ctx, from, to)
		if errors.Is(err, errScheduleChanged) && attempt < maxLoadAttempts {
			continue
		}
		return w, err
	}
}

func (l *Loader) load(ctx context.Context, from, to time.Time) (*Window, error) {
	tx, err := l.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Plan each call for its own range; a cached generic plan cannot tell a
	// 1-minute slice from a whole day and is up to 10× slower.
	if _, err := tx.Exec(ctx, `SET LOCAL plan_cache_mode = force_custom_plan`); err != nil {
		return nil, err
	}
	q := queries.New(tx)
	id, err := scheduleID(ctx, q)
	if err != nil {
		return nil, err
	}

	maxSecs, err := q.MaxDepartureSecs(ctx)
	if err != nil {
		return nil, err
	}

	w := &Window{From: from.In(l.loc), To: to.In(l.loc), ScheduleID: id}
	in := interner{}
	for _, r := range dayRanges(from, to, l.loc, maxSecs) {
		rows, err := q.ScheduledDepartures(ctx, queries.ScheduledDeparturesParams{
			ServiceDate: pgtype.Date{Time: time.Date(r.day.Year, r.day.Month, r.day.Day, 0, 0, 0, 0, time.UTC), Valid: true},
			FromSecs:    r.fromSecs,
			ToSecs:      r.toSecs,
		})
		if err != nil {
			return nil, fmt.Errorf("departures of service day %s: %w", r.day, err)
		}
		start := r.day.Start(l.loc)
		for _, row := range rows {
			d := Departure{
				TripID:       in.str(row.TripID),
				ServiceDate:  r.day,
				StopID:       in.str(row.StopID),
				StopSequence: row.StopSequence,
				RouteID:      in.str(row.RouteID),
				DirectionID:  row.DirectionID,
				Headsign:     in.str(row.Headsign),
				StopHeadsign: in.str(row.StopHeadsign),
				Scheduled:    start.Add(time.Duration(row.DepartureSecs) * time.Second),
				NoPickup:     row.NoPickup,
			}
			if row.ArrivalSecs != row.DepartureSecs {
				d.Arrival = start.Add(time.Duration(row.ArrivalSecs) * time.Second)
			}
			w.Departures = append(w.Departures, d)
		}
	}

	if after, err := scheduleID(ctx, q); err != nil {
		return nil, err
	} else if after != id {
		return nil, errScheduleChanged
	}
	slices.SortFunc(w.Departures, func(a, b Departure) int {
		return cmp.Or(a.Scheduled.Compare(b.Scheduled), cmp.Compare(a.StopID, b.StopID), cmp.Compare(a.TripID, b.TripID))
	})
	return w, nil
}

func scheduleID(ctx context.Context, q *queries.Queries) (int64, error) {
	id, err := q.LiveScheduleID(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoSchedule
	}
	return id, err
}

// interner shares one copy of repeated strings (pole, route, headsign and
// trip ids repeat across thousands of departures).
type interner map[string]string

func (in interner) str(s string) string {
	if v, ok := in[s]; ok {
		return v
	}
	in[s] = s
	return s
}
