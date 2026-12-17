# 0011 — Estimated vehicle positions on the map

- **Status:** accepted (user, 2026-12-17)
- **Date:** 2026-12-17

## Context
The user wants the vehicles that are about to reach the stops around them to move on the map (bus, tram, U-Bahn, S-Bahn), live, like a radar.

What the data allows:
- **There is no open source of real vehicle positions.** VBB's GTFS-RT feed carries TripUpdates only: no VehiclePositions, `TripUpdate.vehicle` is never set (DATA_MODEL §7 #16); VBB's feed page (checked 2026-12-17) lists no other feed and announces none. MobilityData and Transitland list the feed with trip updates only.
- The community HAFAS wrappers (transport.rest) have a "radar" endpoint, but it is unofficial, its terms and limits are unclear, and its positions are also computed from the timetable. It would also be a second upstream polled per area, against rule 7.
- **What we do have is enough to estimate a position:** the snapshot (ARCHITECTURE §3.4) holds, for every trip instance running in `[now − 30 min, now + 90 min)`, its predicted time at every in-scope stop (schedule merged with realtime delays; ~95 % of near-now departures have a TripUpdate, §7 #31), and the poles' coordinates. The static feed also has `shapes.txt` (195 MB, the lines' real paths, §7 #1), which we do not import yet.

Constraints: the app talks only to our backend (rule 6); times on the wire are absolute and the device computes from them (rule 8, ADR-0007); generic layers (ADR-0008); the fetch policy (ARCHITECTURE §4.2) keeps a standing app at ~2 requests/min, and that should stay.

## Decision
1. **Estimate, do not track.** A vehicle's position is derived from its trip's predicted stop times: between leaving stop A and arriving at stop B it moves along the path A→B; between arrival and departure at a stop it stands there. The app says the positions are estimated (a short note in the layer's sheet and the switch's label), the same way it already marks timetable times vs. live times.
2. **The backend sends paths with times, the device animates.** For each selected vehicle the API sends its line (mode, name, colour, headsign), whether its times are realtime, and a **timed path**: the coordinates from its previous stop to some stops after the user's area, with each stop's absolute arrival and departure time (ISO-8601 with offset, as everywhere). The app computes the position for "now" on every frame (a pure function in `src/core`) — no per-second requests, no streaming. A path stays valid until the next answer, which the normal fetch policy brings; a delay that changes in between shows up then (a small jump, accepted).
3. **Which vehicles ("approaching").** Trip instances that will **depart from a pole within 1 km of the request centre within the next 10 min** (horizon) and have **left their first stop** (or will within the horizon), plus those that left a pole in the circle less than 2 min ago. Not cancelled. At most **40** per answer, soonest arrival in the area first. The centre is the cell centre `/v1/nearby` already uses (ADR-0006), so the cell cache works unchanged; only the radius is the layer's own. Horizon, cap and the "just left" time are config values; the numbers above are starting points to be tuned on the phone.
4. **A new layer `vehicles`** next to `transit` (ADR-0008): its own provider and typed payload `VehiclesLayer` in `api/openapi.yaml`, its own switch on the map. It reads the transit snapshot (no database at request time for times) and has the snapshot's version, so cache keys and ETags change exactly when the transit layer's do.
5. **Geometry in two steps.**
   - First: **straight lines between stops.** Needs no new data; makes the idea testable on the phone early.
   - Then: **real paths from `shapes.txt`.** Imported with the static feed (staging schema + swap, ADR-0004), as one simplified line per `shape_id` (PostGIS `geography(LineString)`), plus each trip stop's position along its shape (from `shape_dist_traveled` if VBB fills it, else by projecting the pole onto the line; decided by the data exploration). The builder cuts the piece between two stops out of the line. A trip without a shape, or a pole too far from its shape, falls back to the straight line.
6. **Vehicles without realtime** are shown with their timetable path, dimmed (as timetable times are today).
7. **Mobile rendering:** a small marker per vehicle (mode shape, line colour, line name), rotated in the direction of travel. Updated a few times per second, not at 60 fps through React state; the exact technique (react-native-maps `AnimatedRegion`/`Marker` coordinate updates vs. a Reanimated-driven position) comes out of a spike measured on the iPhone. Off with Reduce Motion (then once a second, no animation), paused in the background. Vehicles are drawn below the departure bubbles and take part in no overlap layout (they move).

### Decided with the user (2026-12-17)
- **Area:** 1 km around the request centre for vehicles (not the ~500 m of the departure circle), same cell snapping. The horizon (10 min) and cap (40) stay starting points, tuned on the phone.
- **Timetable-only vehicles:** shown, dimmed. May change later.
- **U-Bahn:** drawn like every other vehicle, also underground.

## Alternatives considered
- **Real GPS positions:** not available openly for Berlin (see Context). If VBB ever adds VehiclePositions to the feed, the provider can use them where present and keep the estimate as the fallback; the API shape (a timed path) still fits.
- **HAFAS radar via transport.rest:** unofficial, unclear terms, another upstream per area, and positions are estimates as well. No.
- **Backend sends positions, app polls every few seconds:** simplest client, but 10–30× the requests and still jerky between answers; breaks the request budget of §4.2 and goes against ADR-0007's "compute on the device".
- **Server push (SSE `/v1/stream`):** would also deliver delay changes at once, but it is a new protocol for one feature ("Later" in PLAN). Timed paths make it unnecessary for now.
- **Positions inside the `transit` layer payload:** fewer layers, but every departure request would grow by the paths, and the vehicles could not be switched off without a new request.
- **Shapes from the start:** better looking, but the import (195 MB CSV, many duplicate shapes, stop projection) is the biggest piece of work; starting with straight lines proves the feature first.

## Consequences
- First live, moving layer: shows the generic layer system carrying something other than points with labels.
- New in the backend: `transit/vehicles` (pure builder from snapshot + pole coordinates, table-driven tests), the `vehicles` provider, later the shapes import (one more table in the swapped `gtfs` schema, more import time and disk; measured in the task).
- New in the app: `src/core/vehicles.ts` (position and heading at a time, pure, Vitest), a vehicle marker and switch; a frame-rate budget to keep (§4.5 rules get a section for moving markers).
- The answer of `/v1/nearby?layers=…,vehicles` grows by the paths (to be measured; gzip helps, coordinates are repetitive).
- Positions can be wrong between stops (a vehicle waiting at a red light keeps "moving" until the next feed corrects its times); the UI must not claim more precision than it has.
- Limits of the snapshot: it lacks the trip's last stop (arrival only) and `pickup_type = 1` stops (ARCHITECTURE §3.2); the builder needs arrivals there, so the window loader or a side query has to provide them (decided in the builder task).
