# Data Model

> Source of truth for data structures. If code and this document disagree, fix one of them in the same change.
> Anything marked **(verify)** is an assumption that must be checked against real data in Phase 1 and moved to §7.

## 1. Glossary

| Term | Meaning |
|---|---|
| **GTFS** | General Transit Feed Specification. Zip of CSV files describing the schedule. |
| **GTFS-RT** | GTFS Realtime. Protobuf feed with delays/cancellations (TripUpdates), positions, alerts. |
| **VDV** | German transport association standards (VDV 452/453/454). Upstream source of VBB realtime; we never consume VDV directly. |
| **Station** | Group of poles, e.g. "S+U Wedding". `parent_station` if set, else the DHID prefix `de:<AGS>:<station>` of the pole id (§7 #4). |
| **Pole** (Mast) | A physical stop point / platform (`location_type = 0` or empty) with its own coordinates. "Mastscharf" = data at pole precision. |
| **Direction** | `(route, direction_id, headsign)` departing from a pole. |
| **Service day** | The operating day a trip belongs to. Times ≥ 24:00:00 belong to the previous calendar date. |
| **Trip instance** | `(trip_id, service_date)`. The unit realtime updates refer to. |
| **Snapshot** | Immutable in-memory merge of schedule + realtime, versioned. |
| **Layer** | A kind of map content (transit, later toilets, alerts...). |
| **Feature** | One item of a layer on the map (a station, a toilet...). |

## 2. Imported GTFS tables (schema `gtfs`)

Only the columns we use are listed; import all columns of these files anyway (cheap, useful for debugging).

| Table | Key columns we use |
|---|---|
| `agency` | `agency_id`, `agency_name` |
| `routes` | `route_id`, `agency_id`, `route_short_name`, `route_type`, `route_color`, `route_text_color` |
| `trips` | `trip_id`, `route_id`, `service_id`, `trip_headsign`, `direction_id`, `shape_id` |
| `stop_times` | `trip_id`, `stop_sequence`, `stop_id`, `arrival_time`, `departure_time`, `pickup_type`, `drop_off_type` |
| `stops` | `stop_id`, `stop_name`, `stop_lat`, `stop_lon`, `location_type`, `parent_station`, `platform_code` |
| `calendar` | `service_id`, `monday..sunday`, `start_date`, `end_date` |
| `calendar_dates` | `service_id`, `date`, `exception_type` |
| `shapes` | imported since task 11.5 (ADR-0011) into `gtfs.shape_points`, turned into `gtfs.shapes` (§3.8); not needed for departures. No `shape_dist_traveled` (§7 #36) |

Storage notes:
- DDL: `backend/db/gtfs/schema.sql` (read by sqlc; the importer runs it with `gtfs.` → `gtfs_staging.`). All GTFS-reference columns of these files are created; empty CSV values are NULL.
- `arrival_time` / `departure_time` stored as **integer seconds since service-day start** (`arrival_secs`, `departure_secs`), because values like `25:10:00` exist. Keep the raw text column too.
- `stops.geom geography(Point, 4326)` + GiST index.
- Extra column `stops.in_scope boolean` (scope filter, §4).
- Keys and indexes (`backend/db/gtfs/indexes.sql`, built after COPY): primary keys on routes, trips, stops, calendar, calendar_dates `(service_id, date)`, stop_times `(trip_id, stop_sequence)` (duplicates fail the import); indexes `stop_times(stop_id, departure_secs)`, `stop_times(departure_secs)` (schedule window, task 2.2), `trips(service_id)`, `trips(route_id)`, `stops(parent_station)`, GiST on `stops.geom`. No foreign keys (dangling references are a sanity check, task 1.6).

## 3. Derived tables (built after each import, schema `gtfs`)

All derived tables are built by `backend/db/gtfs/derived.sql` in the import transaction (task 1.5). They depend only on the feed, never on the import date.

### 3.1 `service_dates`
Every date on which a service runs, expanded over the feed's **whole validity** (PK `(service_date, service_id)`).

| column | type |
|---|---|
| `service_date` | date |
| `service_id` | text |

Built from `calendar` (weekday + range) plus `calendar_dates` (1 = add, 2 = remove). Changed in 1.5 from "`[today − 1, today + 7]`, rebuilt daily": the whole range is only ~257,000 rows (§7 #22), needs no daily rebuild and keeps imports deterministic.

### 3.2 `pole_directions`
What leaves from each pole. Used for markers and for showing directions with no departure in the window.

| column | type | notes |
|---|---|---|
| `stop_id` | text | pole |
| `station_id` | text | `stops.station_id` (§3.4) |
| `route_id` | text | |
| `line` | text | `route_short_name`, e.g. `U6`, `S1`, `M27` |
| `mode` | text | mapped from `route_type`, §6 (the mapping lives in derived.sql) |
| `direction_id` | smallint | always 0/1 in VBB data (§7 #8); nullable column anyway (optional in GTFS) |
| `headsign` | text | `trip_headsign` (last stop's name if empty), the grouping key, e.g. `U Alt-Tegel (Berlin)` |
| `display_headsign` | text | what riders see at this pole: the most common `coalesce(stop_headsign, trip_headsign)` of the group (§7 #21) |
| `is_terminal` | bool | pole is the last stop for ≥ 95% of the **non-loop** trips of this (route, direction, headsign) at this pole |
| `is_origin` | bool | same with the first stop |
| `is_ring` | bool | S-Bahn line S41/S42 or headsign starting with "Ringbahn" (§7 #11) |
| `trip_count` | bigint | trip instances (trip × service date) over the feed's validity, for ordering |

One row per (pole, route, direction, headsign) that has stop times; unserved poles have none (§7 #12). Indexes on `stop_id` and `station_id`.

Terminal rule: at a terminal pole, arrivals that end there are **not** shown as departures; only the opposite direction is shown.

**API directions of a pole** (task 2.4, `transit.buildPole`; user decision 2026-11-09). Rows are many more than what riders see: at the Wedding area (500 m) 174 rows at 23 poles, mostly short-turn and night variants with no departure in the window (§7 #26). The API applies, in order:
1. **Terminal:** a row with `is_terminal` and no departure in the window is left out (a rare continuing trip keeps it, flagged `isTerminal`).
2. **Merge:** rows with the same label — mode, line, display headsign (without " (Berlin)"), ring flag — are one direction; departures are combined, sorted, cut to the limit. Example: S41 "Ringbahn S 41" from 10+ trip headsigns at one platform.
3. **Trim:** per line and direction of travel (mode, line, `direction_id` of the label's most frequent row), only directions with departures are listed. If none has one, the most frequent (`trip_count`) is listed with an empty list, so a pole still shows which lines stop there (e.g. night lines in the afternoon). This hides empty variants like "U6 → U Seestr." while the U6 runs. Lines suspended for weeks stay listed this way too (e.g. RE2 at Alexanderplatz before 2026-12-13, §7 #27); user decision 2026-11-09. The app keeps these empty directions off the map markers and lists them last in the station sheet (user decision 2026-11-09, after seeing 72 of 151 directions empty around Alexanderplatz at 18:19).

Poles left without directions and stations left without poles are not returned. Wedding 500 m at 17:00: 174 rows → 51 directions.

Loop trips (first station = last station, e.g. Ringbahn full circles, bus 365; §7 #11) never make a pole terminal: at their start and end station they are departures, not arrivals.

### 3.3 `meta` schema (not swapped)

- `meta.feed_imports(id, source, url, etag, last_modified, sha256, started_at, finished_at, status, row_counts jsonb, error)` — migration `0001_meta`
  - `status`: `running` | `succeeded` | `failed` | `skipped` (unchanged upstream).
  - `finished_at` is NULL exactly while `running`; `error` only on `failed`; `sha256` is lowercase hex or NULL (nothing downloaded).
  - `etag` / `last_modified` are stored as raw header text, to send back unchanged in conditional GETs.
  - `row_counts`: rows per table (loaded and derived) plus `in_scope_poles` and `in_scope_stations`; the next import compares against them (sanity check "drop > 50 %").
  - Lifecycle (task 1.2, `internal/transit/static`): a `running` row is opened **before** the download (failed downloads are logged too) → validators + `sha256` are recorded after the download → `skipped` if upstream answered 304 or the hash equals the last **succeeded** row of the same `source`, else the importer closes it as `succeeded` (with `row_counts`) or `failed`. Exception: if the live `gtfs` schema is missing or its layout stamp differs from the binary's (ARCHITECTURE §3.1), the download is forced: no conditional headers, no hash comparison. Rows are closed even when the caller's context is cancelled. Source name of the static feed: `vbb-gtfs`.
- `meta.schema_migrations` (golang-migrate, version + dirty flag). Migrations are embedded in the binary (`backend/db/migrations`) and run on every startup.

### 3.4 `stations`
The station of every pole, because most bus/tram poles have no `parent_station` (§7 #4). The API's `Station` is built from this table.

| column | type | notes |
|---|---|---|
| `station_id` | text | `parent_station`, else the DHID prefix `de:<AGS>:<station>` of the pole id, else the pole id itself |
| `name` | text | the `location_type=1` row's name if it exists, else the most frequent name among its poles |
| `geom` | geography(Point, 4326) | the `location_type=1` row's coordinates if it exists, else the centroid of its poles |
| `modes` | text[] | distinct modes of all directions at its poles, sorted; `{}` if none is served |
| `in_scope` | bool | any of its poles is in scope (§4) |
| `pole_count` | int | poles of the station, served or not |

PK `station_id`, GiST on `geom`. Every pole (`location_type` 0/empty) also gets the column **`stops.station_id`** (decided in 1.5: a column, not a separate mapping table), indexed.

### 3.5 `trip_info`
One row per trip (PK `trip_id`). Kept after the import since task 2.2 (before: a temp table inside derived.sql): `pole_directions` is built from it, and the schedule window needs each trip's service and last stop without aggregating `stop_times` every minute.

| column | type | notes |
|---|---|---|
| `trip_id` | text | |
| `service_id`, `route_id`, `direction_id` | | copied from `trips` |
| `headsign` | text | `trip_headsign`, else the last stop's name: the direction key of `pole_directions` |
| `first_stop_sequence`, `last_stop_sequence` | integer | the last stop is an arrival, never a departure |
| `is_loop` | bool | first and last stop in the same station (§7 #11); NULL if an end has no station |
| `instances` | bigint | service dates of the trip over the feed's validity |

### 3.6 Schedule window (task 2.2, not a table)
A **departure** is a stop time where riders can board: at an in-scope pole, `pickup_type` ≠ 1, not the trip's last stop, on a service date its service runs. Absolute time = service day's noon − 12 h (Europe/Berlin) + `departure_secs`; on DST switch days this start is 23:00 (spring) or 01:00 (autumn) local time, so night times shift against the wall clock (`departures.ServiceDay`, tests in `serviceday_test.go`).

### 3.7 `amenities` schema (Phase 9, ADR-0010, not swapped)
Migration `0002_amenities`. An import replaces one table in one transaction (`DeleteX` + `InsertX` via COPY); each run is a `meta.feed_imports` row (`berlin-toilets`, `berlin-fountains`). `geom` is generated from `lat`/`lng` (as `gtfs.stops`), GiST-indexed. Source fields: §7 #34.

| `amenities.toilets` | type | from the WFS |
|---|---|---|
| `id` | text PK | feature id (`toiletten.2`) |
| `lat`, `lng`, `geom` | float8, geography | Point |
| `address`, `district`, `operator` | text | `standort`, `bezirk`, `betreiber` |
| `kind` | `toilet` or `urinal` | `symbol` (WC / Pissoir) |
| `event_only` | bool | events / funerals only (`symbol` or `oeffnungszeiten`) |
| `opening_hours`, `open_24h` | text, bool | `oeffnungszeiten` as written; `"24h"` |
| `fee_eur`, `payment` | float8, text | `nutzungsentgelt`, `zahlungsart` |
| `accessible`, `mostly_accessible`, `changing_table` | bool (NULL = unknown) | `barrierefrei`, `barrierearm`, `wickeltisch` |

| `amenities.fountains` | type | from the WFS |
|---|---|---|
| `id` | text PK | feature id (`trinkwasserbrunnen.1`) |
| `lat`, `lng`, `geom` | float8, geography | Point |
| `location`, `district`, `model`, `built_year` | text, text, text, smallint | `standort`, `bezirk`, `trinkbrunnenart`, `baujahr` |
| `season_from_month`, `season_to_month` | smallint 1–12 | parsed from `informationen` ("Mai bis Oktober" → 5, 10) |
| `out_of_service` | text | `einschraenkungen` (NULL = in service) |

Nearby (`NearbyToilets`, `NearbyFountains`): every row within `radius_m`, plus the nearest within `max_m` until there are `min_results`; nearest first (ADR-0010: 3 within 2 km).


### 3.8 `shapes` (task 11.5, ADR-0011)
Built by `derived.sql` step 6 from `shapes.txt`, which is COPYed into `gtfs.shape_points` first and emptied afterwards (6 M rows, §7 #36; an optional file: missing → no shapes, vehicles go straight). One row per shape: `shape_id` PK, `lats`, `lons` (`float8[]`, travel order), the line simplified with `ST_Simplify` at 0.00003° (≈ 3.3 m north–south, 2 m east–west), ends kept. A shape with fewer than 2 points after that is left out. Full feed 2026-12-18: 15,546 shapes, 6.0 M → 2.04 M points, 35 MB (of 1.2 GB for the `gtfs` schema); Wedding subset: 285 shapes, 108,814 → 29,981 points.

Stops are placed on a trip's line at request time, not at import (`vehicles.Shape.Locate`, ARCHITECTURE §3.9): all stops of the trip in order, each searched forward from the previous one's place (a later pass of a ring or loop is never taken for an earlier one); a pole more than 100 m from the line has no place, except the trip's first and last stop within 300 m of the line's ends (§7 #40). The way between two consecutive stops is the shape's points between their places, from pole to pole; none (straight line) if a place is missing, the order is backwards, or the way is more than 3 × the straight distance + 500 m.

## 4. Scope

- Import the **full VBB feed**; restrict by `stops.in_scope`.
- Default scope: Berlin bounding box `13.088,52.338,13.761,52.675` (minLon,minLat,maxLon,maxLat), config `PUNKTCHEN_SCOPE_BBOX`. Can later become a polygon.
- A pole (`location_type` 0/empty) is in scope if its coordinates are inside; a `location_type=1` station if any child pole is; entrances and nodes never. Stations grouped by DHID prefix (§3.4) are in scope if any of their poles is. Flagged by the importer after COPY (`stops.in_scope`). Numbers: §7 #12.

## 5. API (contract summary — `api/openapi.yaml` is authoritative)

### 5.1 Endpoints

| Method | Path | Purpose |
|---|---|---|
| GET | `/v1/health` | status + freshness |
| GET | `/v1/layers` | available layers + metadata |
| GET | `/v1/nearby?lat&lng&radius=500&layers=transit` | features around a point, grouped by layer |
| GET | `/v1/stations/{stationId}` | one transit station with all poles and more departures (sheet) |
| POST | `/internal/import` | dev-only: start a GTFS import (`PUNKTCHEN_DEV=true`, else 404); 202 at once, 409 while one runs |

Rules: `radius` 100–1000 (default 500). `layers` comma-separated (`transit`, `toilets`, `fountains`, `vehicles`), default `transit`. Unknown layer → 400. All times ISO-8601 with offset, Europe/Berlin. `/v1/nearby` answers for the centre of the request's geohash cell (precision 7) with `radius` + the cell's half diagonal (~90 m in Berlin; ADR-0006, task 5.1): `meta.cell` names the cell, `distanceMeters` is from its centre.

### 5.2 `/v1/nearby` response

```json
{
  "meta": {
    "generatedAt": "2026-11-05T14:30:12+01:00",
    "cell": "u33dbjh",
    "attribution": ["Data: VBB (CC BY 4.0)"],
    "layers": {
      "transit": { "version": 18342, "realtimeAgeSeconds": 11, "status": "ok" }
    }
  },
  "layers": {
    "transit": {
      "layer": "transit",
      "features": [
        {
          "id": "de:11000:900009104",
          "kind": "station",
          "name": "U Wedding",
          "location": { "lat": 52.5427, "lng": 13.3660 },
          "distanceMeters": 140,
          "modes": ["ubahn", "bus"],
          "poles": [
            {
              "id": "de:11000:900009104::1",
              "location": { "lat": 52.5426, "lng": 13.3658 },
              "platform": "1",
              "description": "U Bahnsteig Gleis 1",
              "directions": [
                {
                  "line": "U6",
                  "mode": "ubahn",
                  "color": "#8C6DAB",
                  "headsign": "Alt-Mariendorf",
                  "isTerminal": false,
                  "isRing": false,
                  "departures": [
                    {
                      "tripId": "123456",
                      "serviceDate": "2026-11-05",
                      "scheduled": "2026-11-05T14:32:00+01:00",
                      "predicted": "2026-11-05T14:33:00+01:00",
                      "delaySeconds": 60,
                      "source": "realtime",
                      "cancelled": false
                    }
                  ]
                }
              ]
            }
          ]
        }
      ]
    }
  }
}
```

- `layers.toilets` / `layers.fountains` (Phase 9, ADR-0010; schemas `Toilet`, `Fountain` in `api/openapi.yaml`): every feature within the search radius, filled up to the nearest 3 within 2 km, nearest first, `distanceMeters` from the cell centre. Toilet: `kind` (`toilet` / `urinal`), `address`, `district`, `operator`, `eventOnly`, `openingHours` (source text), `open24h`, `feeEuro`, `payment`, `accessible`, `mostlyAccessible`, `changingTable` (null = unknown). Fountain: `place`, `district`, `model`, `builtYear`, `season {fromMonth, toMonth}`, `outOfService` (reason text or null); the app decides "in season" from the device date. Both: `meta.layers.<id>.version` = id of the last import that changed the data.
- `layers.vehicles` (Phase 11, ADR-0011, task 11.2; schemas `VehiclesLayer`, `Vehicle`, `PathStop`): estimated positions of the vehicles that leave or end at a pole within **1 km** of the cell centre in the next 10 min, or left one in the last 2 min; at most 40, soonest first; `radius` does not change the area. Per vehicle: `id` (`serviceDate/tripId`), `tripId`, `serviceDate`, `line`, `mode`, `color` (as `Direction.color`), `headsign` (locality suffix dropped), `source` (`realtime` / `scheduled`, the app dims the latter) and `path`: stops with `stopId`, `location`, `arrive`, `depart` (absolute times) and, except on the last stop, `line`: the way to the next stop as an encoded polyline (Google's format, precision 5; from this stop's location to the next one's; missing → straight line; §3.8, task 11.5). The vehicle stands at a stop from `arrive` to `depart` and moves to the next stop's `arrive`; before the first `arrive` it is not there yet. Rules and dwell model: ARCHITECTURE §3.9. Version and health = the transit layer's (same snapshot); like departures, paths are cut at the snapshot's time.
  ```json
  { "id": "2026-12-17/314026542", "tripId": "314026542", "serviceDate": "2026-12-17", "line": "S9", "mode": "sbahn",
    "color": "#992746", "headsign": "Flughafen BER", "source": "realtime",
    "path": [ { "stopId": "de:11000:900100004:1:50", "location": { "lat": 52.514193, "lng": 13.419471 },
                "arrive": "2026-12-17T23:24:24+01:00", "depart": "2026-12-17T23:24:54+01:00" }, … ] }
  ```
  Size (live, Thursday 2026-12-17 23:23; the example above is a real vehicle of that answer): Wedding 24 vehicles, 22.5 KB / 2.9 KB gzip; Alexanderplatz 40 vehicles (214 path stops, at most 10 per vehicle), 40.7 KB / 4.2 KB gzip; all four layers at Alexanderplatz 10.8 KB gzip. Paths are not trimmed. With `line` (task 11.5; live, Friday 2026-12-18 21:54): Wedding 30 vehicles, 135 legs all with a line, 36.4 KB / 6.7 KB gzip; Alexanderplatz 40 vehicles, 148 legs all with a line, 42.9 KB / 7.3 KB gzip (all four layers 14.2 KB gzip).
- `predicted` and `delaySeconds` are null when `source = "scheduled"`.
- Max 3 departures per direction in `/nearby`; max 10 in `/stations/{id}`. Departures start at the snapshot's time (`GeneratedAt`), not the request time, so a response depends only on the snapshot version; the app drops the ones that left since.
- Which directions a pole lists: §3.2 "API directions of a pole".
- `color`: the feed's `route_color`, else VBB's official line colour list (embedded, `backend/internal/transit/data/`, matched by agency, line and mode; §7 #25), else null.
- `modes` (station) and directions are ordered by mode: regional, sbahn, ubahn, tram, bus, ferry, other; directions then by line (natural order: M4 < M10) and headsign.
- Station names and headsigns drop VBB's locality suffix " (Berlin)" (§7 #3); other localities stay ("Rathaus (Potsdam)").
- `/v1/nearby` lists only the poles inside the circle, nearest first; `/v1/stations/{id}` all served poles of the station in scope, ordered by their most important mode (rail platforms first), platform, id.
- `description`: the pole's GTFS `stop_desc` (trimmed, null if empty), e.g. "Bushalt Müllerstraße ht. Lindower Straße"; the app shortens it for the sheet (§7 #28).
- Station and pole IDs above are real VBB formats (§7 #3, #4); the `tripId` value is illustrative (real ones are numeric, e.g. `303041996`).

### 5.3 Errors

`{ "error": { "code": "invalid_argument", "message": "radius must be between 100 and 1000" } }` with matching HTTP status.

| Status | `code` | When |
|---|---|---|
| 400 | `invalid_argument` | bad or missing parameters (all problems in one message, e.g. `lat must be between -90 and 90; radius must be between 100 and 1000`), unknown or repeated layer |
| 404 | `not_found` | unknown path; station with no served pole in scope |
| 409 | `conflict` | `/internal/import` while an import runs |
| 500 | `internal` | unexpected error (details only in the log) |
| 503 | `unavailable` | station sheet before the first departures snapshot |

`/v1/nearby` does not fail when a layer has no data: 200, the layer is `down` in `meta.layers` and missing from `layers` (task 2.5).

### 5.4 Caching headers

- `ETag` (weak) on every `/v1/nearby` and `/v1/stations/*` response; `304` with empty body on match (task 5.3). A failed layer → no ETag.
- `Cache-Control: no-cache` (clients must revalidate; ETag makes it cheap).
- JSON bodies are gzip-compressed when the client sends `Accept-Encoding: gzip` (task 5.3).

## 6. Mode mapping (`route_type` → `mode`)

VBB uses **extended route types**. Values present in the feed of 2026-08-21 (§7 #5) are marked ✓; the others are fallbacks for future feeds.

| route_type | mode | UI | in feed |
|---|---|---|---|
| 109 | `sbahn` | S-Bahn | ✓ |
| 400 | `ubahn` | U-Bahn | ✓ |
| 900 | `tram` | Tram | ✓ |
| 700, 3 | `bus` | Bus (also rail replacement buses named S…/U…, §7 #6) | ✓ ✓ |
| 1000, 4 | `ferry` | Ferry | ✓ – |
| 100, 106, 2 | `regional` | RE/RB | ✓ ✓ – |
| 0 | `tram` | basic type fallback | – |
| 1 | `ubahn` | basic type fallback | – |
| anything else | `other` | log once per value | – |

## 7. Verified facts (fill during Phase 1+)

> Every entry: fact, how it was verified (query/file), date. Remove the matching **(verify)** marks above.

Evidence tool: `backend/internal/tools/gtfsexplore` (task 1.1, not shipped). Unless noted, numbers are from the **current** feed `https://www.vbb.de/gtfs` downloaded 2026-11-08 (files dated 2026-11-05, sha256 `d9625924…c4df7`), see #15: "static" = `go run ./internal/tools/gtfsexplore static -zip …`, "stops" = `… stops -id/-name`, "rt" = `… rt` on 5 live GTFS-RT samples of 2026-11-08 22:59–23:00 UTC (Sunday → Monday 00:00 Berlin).

| # | Fact | Evidence | Date |
|---|---|---|---|
| 1 | **Static feed shape.** Zip 84,505,287 bytes (~650 MB unzipped). Files: agency (32), calendar, calendar_dates, frequencies (header only, no frequency-based trips), levels, pathways, routes (1,275), shapes (195 MB), stop_times (411 MB, 5,836,294 rows), stops (42,289), transfers, trips (263,715). **No `feed_info.txt`.** | static | 2026-11-08 |
| 2 | **Validity / republishing (verify #9).** All 3,200 `calendar` rows run 2026-11-05 … 2027-12-11; `calendar_dates` same range (101,963 added, 63,767 removed dates). VBB's open-data page states "Aktualisierung: 2x wöchentlich" for this file. The daily check stays; the real cadence will show in `meta.feed_imports`. | static, open-data page | 2026-11-09 |
| 3 | **stop_id formats (verify #1).** Stations (`location_type=1`, 880): `de:<AGS>:<9 digits>`, e.g. `de:11000:900009104` "S+U Wedding (Berlin)". Poles (`0`, 28,105): `de:<AGS>:<station>::<n>` (26,416, e.g. `de:11000:900009104::3`), `de:<AGS>:<station>:<area>:<platform>` (1,133, rail, e.g. `de:11000:900009104:1:50`), bare `de:<AGS>:<station>` (179), numeric non-DHID (352, outside Berlin, e.g. `000000104801`), a few others. Entrances (`2`, 6,494) and generic nodes (`3`, 6,810) have numeric ids (e.g. `000300158001`) and exist for pathways. `stop_times` references only `location_type=0`. Names carry a locality suffix: "(Berlin)". | static, stops | 2026-11-08 |
| 4 | **Pole → station (verify #1).** Only 2,135 poles have `parent_station` (2,099 of them = their DHID prefix). Bus/tram poles of the same station usually have **no parent**: at S+U Wedding the U-Bahn (`::1`, `::2`) and S-Bahn (`:1:50`, `:1:51`) poles have parent `de:11000:900009104`, the bus poles `::3`–`::8` have none. 22,441 poles have a DHID prefix that is not in `stops.txt` at all. ⇒ station = `parent_station`, else DHID prefix, else the pole (13,089 distinct prefixes). A prefix "station" has no row of its own: name and location must be derived from its poles; 53 prefixes have poles with different names (e.g. `de:11000:900003155`: "Alt-Moabit/Rathaus Tiergarten (Berlin)" / "Rathaus Tiergarten (Berlin)"). "S Wedding/Martha-Ndumbe-Platz" (`de:11000:900008103`) is a separate station 150 m away. | static, stops | 2026-11-08 |
| 5 | **route_type values (verify #4).** 700 bus (1,061 routes / 190,077 trips), 3 bus (33 / 497), 900 tram (48 / 31,805), 109 S-Bahn (53 / 22,027), 400 U-Bahn (9 / 11,708), 100 regional (49 / 5,514), 106 regional (14 / 1,358), 1000 ferry (8 / 729). No 0, 1, 2, 4. `route_id` format `<n>_<route_type>`, e.g. `17521_400`. `route_type=109` also contains `RB31` and `RE10`. Tram short names include non-Berlin lines `1`–`6` (Potsdam, Cottbus, …) besides `M1`…`M17`, `12`…`99`. | static, routes.txt | 2026-11-08 |
| 6 | **Rail replacement buses.** 25 `route_type=700` routes carry rail line names (S1 ×2, S2, S3, S3A, S3B, S41, S42, S46, S46A, S46X, S47, S5, S7, S75, S7A, S7B, S8, S9, S9A, S9X, U2, U5, U6). ⇒ mode comes from `route_type`, never from the line name; a "U6" direction can be a bus. | routes.txt | 2026-11-08 |
| 7 | **route_color.** Set for U-Bahn 100 %, S-Bahn 87 %, regional 71–76 %, tram 37.5 %, bus 6 %, ferry 0 %. ⇒ API `color` is often null; the app needs per-mode default colors. VBB publishes official colors for regional, S- and U-Bahn lines separately (`linienfarben.zip` on the open-data page, CSV, April 2026), usable as override; nothing official for tram/bus. | static, open-data page | 2026-11-09 |
| 8 | **direction_id (verify #6).** Set on 100 % of trips (0: 137,504, 1: 126,211). `trip_headsign` empty on only 32 trips (filled with the last stop's name in `pole_directions`). `trip_id` numeric (e.g. `310952817`), `service_id` small integers as text (e.g. `1010`). | static | 2026-11-08 |
| 9 | **platform_code (verify #7).** 6.5 % of all poles. By mode of the poles' trips: U-Bahn 99.0 % (396 poles), S-Bahn 54.3 % (451), regional 66–67 %, tram 10.4 %, bus 1.8 %, ferry 0 %. ⇒ `Pole.platform` is nullable; the UI needs a fallback label (e.g. direction headsign). | static | 2026-11-08 |
| 10 | **Times past 24:00 (verify #8).** Max `departure_time` `31:17:00` (trip 310876822). 223,320 departures (3.8 %) ≥ 24:00, 30,448 ≥ 27:00, 689 ≥ 30:00; 8,921 trips *start* ≥ 24:00. No unparseable times. ⇒ the schedule window must include trips of the previous service day up to +31:17 h (use a margin, e.g. 32 h). `pickup_type`/`drop_off_type` mostly 0; 5,644 no-pickup and 3,328 no-drop-off stop times. | static | 2026-11-08 |
| 11 | **Ring and loop lines (verify #5).** S41/S42 (`route_type=109`): full-circle trips start and end at S Beusselstr. with headsign **"Ringbahn S 41"** / **"Ringbahn S 42"** (909 / 1,062 trips, all `direction_id=0`); partial trips have normal station headsigns (e.g. "S Westend (Berlin)"). ⇒ `isRing` = S-Bahn line S41/S42, or headsign starting with "Ringbahn". 67 other lines (mostly buses, e.g. 365 "S Baumschulenweg") have loop trips (first station = last station, headsign = that station). ⇒ terminal/origin detection (§3.2) must treat loop trips separately, otherwise a loop's start pole is marked terminal and its departures are hidden. | static (loops section) | 2026-11-08 |
| 12 | **Scope (bbox), task 1.4.** The default bbox `13.088,52.338,13.761,52.675` contains **10,841 poles** in **3,914 stations** (grouped as §3.4; without the DHID rule it would be 9,912 "stations"). Berlin (AGS `11000`): 2,974 stations, 8,903 poles; the rest are Brandenburg suburbs inside the rectangle (e.g. AGS 12069 Potsdam-Mittelmark 140 stations, 12054 Potsdam 94). Poles served per mode: bus 8,198 (700 + 3), tram 893, U-Bahn 396 (all of them), S-Bahn 339, regional 133, ferry 13. **1,184 in-scope poles have no stop_times at all** (not served in this feed) → only served poles get directions/markers. Entrances and nodes (`location_type` 2/3) are never flagged. | LoadRealFeed test on the 2026-11-05 feed | 2026-11-09 |
| 13 | **GTFS-RT HTTP.** `HEAD`/`GET` return `ETag` and `Last-Modified`; `If-None-Match` → `304` with empty body. gzip and zstd are supported (ETag differs per encoding). Live: `Content-Type: application/protobuf; schedule_sha256=d8202ba3` (meaning unknown: it is not the sha256 of either static zip). ~4.9–6.7 MB raw, ~1 MB gzip. `Last-Modified` changes every few seconds; one sample's `header.timestamp` was already 2 min 14 s old at fetch (lag happens). A staging feed exists at `https://staging.gtfsrt.vbb.de/data` for testing new feed features. Source code: https://github.com/OpenDataVBB/gtfs-rt-feed. | record, HEAD, open-data page | 2026-11-09 |
| 14 | **GTFS-RT can be empty and stale.** From ≤ 22:45 to ≥ 22:57 UTC on 2026-11-08 the feed returned a 15-byte FeedMessage: version 2.0, FULL_DATASET, **0 entities**, `header.timestamp` 2026-10-30T19:04:09Z (9 days old). Before and after, a live feed was served. ⇒ freshness and health must use `header.timestamp`, not HTTP success; an empty feed is "no data", not "no delays", and must not wipe realtime state silently. Fixture: `backend/testdata/gtfsrt/vbb-empty-stale.pb`. **Seen again** on 2026-11-09 from ≤ 20:54 UTC (same 2026-10-30 header; backend log, then 304s): the server kept the last state, stopped merging it after 5 min and reported degraded, as designed (task 4.4). **A pause around midnight Berlin time on two nights in a row:** on 2026-11-08 the empty feed from ≤ 23:45 to ≥ 23:57; on 2026-11-09 the feed stopped changing from 23:51:35 to 00:03 (upstream answered 304, no empty feed logged; `punktchen_gtfsrt_feed_age_seconds` rose to 185 s and beyond, health degraded, ok again at 00:03). About 12 min each. ⇒ a short `degraded` around midnight is to be expected; whether it happens every night needs more nights. **Again on 2026-12-18** from ≤ 22:07 UTC (23:07 Berlin, ≥ 22:13 UTC): a 35-byte feed, `Last-Modified` and `header.timestamp` 2026-12-15T02:23:13Z (3.8 days old). As designed, realtime stopped being merged, health degraded, and every departure and vehicle went `scheduled` (all vehicles dimmed on the phone); vehicles whose predicted times had been late or early jumped to their timetable place at that moment. | record, rt; backend log and metrics; `curl` of the feed headers on 2026-12-18 | 2026-12-18 |
| 15 | **Which static feed matches GTFS-RT.** The former default `PUNKTCHEN_GTFS_URL` (unternehmen.vbb.de `gtfs-mastscharf/GTFS.zip`) is **stale**: Last-Modified 2026-08-21, valid only until 2026-12-12; only 46.9 % of RT `trip_id`s exist in it (almost only S-Bahn). The open-data page (https://unternehmen.vbb.de/digitale-services/datensaetze/) links **`https://unternehmen.vbb.de/gtfs`**; `https://www.vbb.de/gtfs` (and `/vbbgtfs` → 307) serves the same file (same length, `filename="gtfs.zip"`). It is equally pole-precise and **100 %** of RT `trip_id`s and 98.7 % of RT `stop_id`s match it. It sends **no ETag / Last-Modified** → change detection by SHA-256 only (full 84.5 MB download per check). A separate "inkl. Flex" download (`/gtfs-flex`, 31 KB) holds only on-demand services; not used. Default switched to the official link on 2026-11-09. | download, rt with both zips, open-data page | 2026-11-09 |
| 16 | **GTFS-RT content.** FULL_DATASET with **TripUpdates only** (no VehiclePositions, no Alerts), ~4,900 entities. `header.timestamp` 2–18 s old at fetch. TripDescriptor: `trip_id`, `route_id`, `start_date`, `direction_id` always set; **`start_time` never**; `schedule_relationship` SCHEDULED, rarely CANCELED (5 of 24,686). `TripUpdate.timestamp` always set, `TripUpdate.delay` and `vehicle` never. | rt | 2026-11-08 |
| 17 | **RT trip identity (verify #3).** RT uses the static `trip_id` + `start_date` (`YYYYMMDD`) directly; `route_id` equals the static one in 100 %. `start_date` is the service day: at 00:00 Berlin on 2026-11-09, 5,893 of 24,686 updates still had `start_date=20261108` (trips of the previous service day). | rt | 2026-11-08 |
| 18 | **RT stop identity (verify #2).** `stop_id` always set: 98.7 % are static poles (`location_type=0`), never stations; 1.3 % are bare station numbers without DHID (e.g. `900220139` for poles `de:12069:900220139::1`/`::2`) → pole unknown, use `stop_sequence` (set on 98.7 %). Times are absolute: `arrival.time` / `departure.time` set on ~99.8 %, `delay` only on ~24 % of all events (Sunday night; most TripUpdates are for trips that have not started). On trips running at the header time 91–96 % of stop time updates carry a delay (#19). The feed's README explains it: each matched trip is merged with a TripUpdate built from the schedule, so **an event with `time` but no `delay` is schedule-filled, not realtime**. ⇒ a departure counts as `source=realtime` only if its event has `delay` (or a time that differs from the schedule); delay = time − scheduled. STU `schedule_relationship`: SCHEDULED 471,907, SKIPPED 6,015, NO_DATA 331. ~19 STUs per TripUpdate. Arrival delay: min −281 s, p10 −60 s, median 0, p90 +60 s, max +2,520 s. | rt | 2026-11-08 |
| 19 | **RT coverage by mode (task 4.0).** Coverage = trips scheduled to run at the feed's header time (routes serving an in-scope pole) whose TripUpdate has a real delay (#18). Sun 2026-11-08 23:59 / Mon 2026-11-09 19:46 / Tue 2026-11-10 08:03 / Tue 12:30 (Berlin), running trips 720 / 1,783 / 2,340 / 2,180: **all 86.6 / 88.0 / 85.9 / 84.5 %**; U-Bahn 79.5 / 100 / 100 / 100 %; tram 92.1 / 91.1 / 88.6 / 86.8 %; bus 86.0 / 88.7 / 86.4 / 84.6 %; S-Bahn 97.7 / 80.5 / 79.5 / 82.7 %; regional 66.8 / 74.6 / 68.1 / 66.1 %; ferry 0 % (1–2 running trips, never a TripUpdate). Trips without realtime have no TripUpdate at all (regional 25–35 %, bus and tram ~10 %; U-Bahn only around midnight, 12 of 59 trips) or a TripUpdate without delays (S-Bahn ~16 % on weekdays). Of the running trips 58–68 % have a delay ≠ 0. Every TripUpdate `trip_id` is in the imported schedule (100 % in all 11 samples). Feed size on a weekday: 8,540 TripUpdates in the evening, 10,500–10,700 in the daytime (11 MB uncompressed; 4,900 on Sunday night), of which 80–87 % are for trips not running at that moment (mostly later trips, schedule-filled; S-Bahn alone ~3,000). That is why the *mix* of TripUpdates by mode (U-Bahn 1.7 %, S-Bahn 61 % on Sunday night) says nothing about coverage; an earlier version of this row read it that way. The provider page states "limited data coverage since 2026-06-04". ⇒ ~85 % of running trips are realtime at any time of day, U-Bahn and tram included: **no extra realtime source needed**; the schedule fallback covers the rest. | `gtfsexplore coverage` on 11 samples in `data/gtfsrt/` (4 times), provider page | 2026-11-10 |
| 20 | **GTFS-RT usage terms** (provider page https://production.gtfsrt.vbb.de/): rate limit **7 requests/minute since 2026-11-02** (was 60; "allows fetching every 10 seconds"); send `Accept-Encoding: gzip` or `zstd`; informative `User-Agent` with contact info required, generic ones may be blocked; Atom feed for downtime notices; CORS enabled; CC BY 4.0. | provider page | 2026-11-08 |
| 21 | **stop_headsign.** Set on 40 % of stop_times (2,327,520 of 5,836,294). Of those, 28 % equal the trip headsign or drop its " (Berlin)" suffix ("U Hermannplatz/Urbanstr. (Berlin)" → "U Hermannplatz"); **72 % are a different text**: the intermediate destination shown on the vehicle at that stop (M27 to "Hadlichstr." shows "S+U Pankow") or a real name where the trip headsign is generic (trip "Berlin" → stop "Stralau"). ⇒ group directions by `trip_headsign` (stable), show `display_headsign` (most common stop headsign at the pole). In the derived table, 29,950 of 125,215 directions show a text other than their trip headsign. | awk over stop_times.txt + trips.txt; LoadRealFeed | 2026-11-09 |
| 22 | **Derived tables (task 1.5), current feed.** `service_dates` 257,451 rows (whole validity); `pole_directions` 125,215 (7,066 terminal, 7,933 origin, 1,525 ring); `stations` 13,431 in the whole VBB area, 3,914 in scope, 3,881 of them with at least one direction. Build time on the dev PC: COPY ~10 s, keys/indexes + ANALYZE ~20–60 s, derived tables ~55–70 s; whole import 1.5–2.7 min, peak Go memory 18–22 MB. Wedding subset fixture (`backend/testdata/gtfs/vbb-wedding-800m.zip`, 2.7 MB): 17 stations, 13,394 trips, 343,256 stop_times; it contains every trip of the GTFS-RT fixtures. | LoadRealFeed, TestWeddingSubset | 2026-11-09 |
| 23 | **Nearby query (task 1.8)** `NearbyPoles` (`backend/db/queries/nearby.sql`): served, in-scope poles in a circle, grouped by station, nearest station first. "Wedding 500 m" (52.5427, 13.3660): 23 poles in 7 stations; S+U Wedding is **one** station with its 6 served poles (U `::1`/`::2`, S `:1:50`/`:1:51`, bus `::3`/`::4`; unserved `::5`/`::6`/`::8` left out); S Wedding/Martha-Ndumbe-Platz separate at 293 m. Speed on the full feed (GiST `stops_geom_idx` + `pole_directions_stop_idx`, no seq scan): median **2.8 ms** via pgx (prepared, warm); Alexanderplatz 1000 m (densest, max radius) 119 poles, 11.9 ms; the very first call after start ~90 ms (planning + cold cache). **Same name, two stations:** "U Reinickendorfer Str." is `de:11000:900008104` (bus) and `de:11000:900008102` (U-Bahn + bus), 200 m apart — DHID splits them, so the API will list both; how to present same-name neighbours is a Phase 2/3 UI question. | NearbyPoles on the dev DB (EXPLAIN ANALYZE) and in TestImportRealFeed / TestNearbyPolesWedding | 2026-11-09 |
| 24 | **Schedule window (task 2.2).** Feed of 2026-11-08 (282,294 trips, 6,247,945 stop_times): 17:00 + 92 min → **88,665** boardable departures at in-scope poles; a 1-minute slice ~900; 00:15 + 92 min → 23,170. In the Wedding subset **all** 1,629 departures between 00:15 and 01:45 on a Tuesday belong to Monday's service day (coded 24:15–25:45): VBB's night network lives on the previous service day, so the window must always ask yesterday too. Loader = plain SQL definition (NOT EXISTS later stop, service day noon − 12 h in SQL) on the Wedding subset, both windows. Speed: dev DB 92-min window ~0.5 s, night window ~0.15 s, 1-minute slice ~70 ms; in the fresh test container right after the import 1.3 s / 1.0 s / 170 ms. | TestLoadWindowWedding, TestImportRealFeed, EXPLAIN ANALYZE on the dev DB | 2026-11-09 |
| 25 | **VBB line colour list (`linienfarben.zip`, task 2.4).** 2,540-byte zip with `20260828-linienfarben.csv` (ISO-8859-1, CRLF, `;`), 155 rows: regional, S-Bahn, U-Bahn, plus city tram/bus lines of Brandenburg an der Havel, Cottbus, Frankfurt (Oder) and Potsdam; 3 generic rows without agency (`Tram` #E2001A, `Bus` #A5027D, `Fähre` #009BD5 — candidates for the app's per-mode defaults, task 7.1). Columns `Linie`, `agency_id`, `route_Type`, R/G/B, `background_Hex` (empty on 72 rows), text R/G/B. `agency_id` uses the GTFS ids (1 S-Bahn Berlin, 796 BVG, 108 DB Regio, …). Against the 2026-11-05 feed: 130 of 152 line rows match a route by (agency, short name, route_type); 9 regional rows say 100 where the feed says 106 (same mode), RB34/RB66 are buses (rail replacement) in the feed, others (S45, Brandenburg buses B–W under another agency) have no route. **Where a route has `route_color`, it equals the list (0 of 155 differ).** ⇒ key = (agency, line, mode). In-scope directions with a colour: S-Bahn 97.5 % → **100 %**, regional 91.4 % → 97.7 %, U-Bahn 100 %, tram 2.9 %, bus 2.6 %, ferry 0 % (unchanged). | psql on the dev DB with the CSV in a temp table | 2026-11-09 |
| 26 | **Direction variants per pole.** `pole_directions` has a row per (route, direction_id, trip headsign), so one platform carries many variants: S+U Wedding S-Bahn platform 1 lists S41 "Ringbahn S 41" from 10+ trip headsigns, plus S41 to S Greifswalder Str./S Ostkreuz/S Treptower Park; U6 platform 2 has U Alt-Tegel, U Kurt-Schumacher-Platz and U Seestr.; bus poles have night variants (N6 to 4 destinations). Wedding subset, 500 m around U Wedding, Tue 2026-11-10 17:00: 174 rows at 23 poles, 121 distinct labels, **51** directions after the §3.2 rules (99 departures). That afternoon the U6 north of Wedding ran only to U Kurt-Schumacher-Platz in this feed (Alt-Tegel variant without departures). Full feed: Wedding 500 m 52 directions (26 KB JSON), Alexanderplatz 1000 m 27 stations / 297 directions (135 KB JSON uncompressed); transit `Nearby` median 4.5 ms / 12.1 ms. | TestProviderWeddingGolden (testdata/*.golden.json), TestImportRealFeed | 2026-11-09 |
| 27 | **Spot check vs. VBB departure board (task 2.6).** 5 stations, 69 directions (S, U, tram, bus, regional, ferry), Monday 2026-11-09 13:06–14:38: **every scheduled time equals fahrinfo.vbb.de**. Not times: (a) lines suspended for weeks keep a direction with an empty list (§3.2 fallback): RE2/RE7/RB14/RB23 stop at S+U Alexanderplatz only from 2026-12-13 in this feed, trams M1/12 at U Eberswalder Str. replaced by buses; (b) some `trip_headsign`s are less precise than VBB's own board (RE1 "Hauptbahnhof" = Magdeburg Hbf, loop bus 114 "S Wannsee Bhf" vs "Heckeshorn"); (c) VBB's board merges nearby stops (Alexanderplatz/Gontardstr., S Wedding/Martha-Ndumbe-Platz) that DHID keeps apart. | browser: fahrinfo.vbb.de webapp vs `/v1/stations/{id}` on the dev DB | 2026-11-09 |
| 28 | **Pole descriptions (`stop_desc`, task 3.6).** Served in-scope poles: `stop_desc` set on 99.6 % of bus poles and 100 % of tram, U-, S-Bahn, regional and ferry poles; `platform_code` only on 5.1 % of bus and 14.9 % of tram poles (99 % U-Bahn, 65 % S-Bahn). It says where the pole is: "Bushalt Müllerstraße ht. Lindower Straße" (ht. = hinter, also "hinter", "vor", "Richtung …"), "Tramsteig …", "S-Bahnsteig Gleis 1", "U Bahnsteig Gleis 2", "Bahnsteig Gleis 3", "Ersatzhalt …" (rail replacement stop). Prefixes of 9,628 served poles: Bushalt 7,634, Tramsteig 612, S-Bahnsteig 334, U Bahnsteig 322, Ersatzhalt 211, Bahnsteig 151, Tramhalt 140, plus ~20 spellings of combined bus/tram stops ("Tram- u. Bushalt", "Tram-/Bussteig", "Bus- u. Tramhalt", …), bus station bays "Bussteig A3", one "VERWEIST: Bushalt" and 43 empty. ⇒ API `Pole.description` (raw, trimmed); the app drops the bus/tram prefix for sheet titles (`poleTitle`), keeps rail and "Ersatzhalt" text. | psql on the dev DB (live feed of 2026-11-05) | 2026-11-09 |
| 29 | **GTFS-RT TripUpdate fields (task 4.2).** Full feed Monday 2026-11-09 19:46 Berlin (8,541 TripUpdates) and the 4 Wedding fixtures: `trip_id`, `start_date` and `TripUpdate.timestamp` set on every TripUpdate; no trip instance `(trip_id, start_date)` twice in a feed; trip `schedule_relationship` only SCHEDULED (8,527) and CANCELED (14); `stop_sequence` strictly increasing within a TripUpdate, missing on 1.2 % of stop time updates (2,166 of 174,539); every feed `FULL_DATASET`. **One feed carries two service days:** at 19:46 on Monday 4,183 TripUpdates for 2026-11-09 and 4,358 for 2026-11-10 (tomorrow's trips, schedule-filled, no delays); at 23:59 on Sunday 76 for the 8th and 408 for the 9th (Wedding subset). ⇒ key realtime by `(trip_id, start_date)`. Some first stops have an arrival time after the departure time (U-Bahn trip 310886899: arrival 23:04:30, departure 23:04:00 with delay +0 s): use the departure event for departures. | probe on `data/gtfsrt/vbb-20261109T184616Z.pb` + fixtures; `realtime` parse golden | 2026-11-09 |
| 30 | **RT `stop_sequence` = static `stop_sequence` (task 4.3).** Wedding subset schedule (feed of 2026-11-05) merged with the recorded feed of 2026-11-08 23:00:36 UTC, window 2026-11-08 22:58:36 + 92 min: 1,846 scheduled departures, 940 with a TripUpdate, 710 with a real delay, 7 at SKIPPED stops; **every update with a departure's stop_sequence names the departure's pole or its station number** (0 mismatches). No departure needed delay propagation: VBB sends an update for every stop of a trip. ⇒ match by stop_sequence, then stop_id (ARCHITECTURE §3.4). | `realtime` TestMergeWeddingFixture | 2026-11-09 |
| 31 | **TripUpdates cover trips around now only (task 4.6).** Recorded feed Monday 2026-11-09 19:46 Berlin against the current schedule, snapshot window (−30…+90 min, 93,561 departures; 53.7 % with a TripUpdate). Share of departures whose trip instance has a TripUpdate, by scheduled time relative to the feed: −30…−15 min 65.5 %, −15…0 96.1 %, 0…+15 94.6 %, +15…+30 66.1 %, +30…+45 36.6 %, +45…+60 19.5 %, +60…+90 14.2 % (with an own delay: 58.8 / 89.1 / 88.3 / 58.9 / 29.8 / 12.1 / 4.8 %). Trips enter the feed shortly before they start and leave after they end. ⇒ `punktchen_rt_match_ratio` counts only departures within ±15 min of now (otherwise it would measure the window's shape); far-ahead departures show the timetable until their trip starts. Live: 0.93 (Monday 22:24, 3 samples 30 s apart); Wedding fixture 0.91. | throwaway probe (feed + Compose db), deleted; `realtime` TestMergeWeddingFixture; live `/metrics` | 2026-11-09 |
| 32 | **Platforms and street sides of one stop are separate poles, close together (task 7.8).** Distances between served poles of one station (live schedule, 2026-11-10): S+U Wedding S-Bahn Gleis 1 ↔ 2 9 m, U6 Gleis 1 ↔ 2 10 m, S ↔ U platforms 171–184 m; U Leopoldplatz U6 and U9 platforms 4–16 m apart (one station, `platform_code` "1 (U6)", "1 (U9)", …); bus stops on both sides of a street 24–49 m (Müllerstr. ht. Lindower ↔ vor Lynarstr. 27 m, both 120/147). Poles of one station within 36 m can serve unrelated lines at a corner (S Wedding/Martha-Ndumbe-Platz: 247 ↔ M27), and two poles can share a line only through an idle variant (U Leopoldplatz Nazarethkirchstr. ↔ Müllerstr. ht. Schulstr.: 120 ending at U Leopoldplatz, 28 m). On real `/v1/nearby` answers (Wedding, Leopoldplatz, Alexanderplatz, Gesundbrunnen, Hermannplatz, Zoo) the rule "same station, same main mode; rail ≤ 60 m, street ≤ 50 m with a shared running line" joins exactly the go/return pairs and platform sets (e.g. Gesundbrunnen S-Bahn Gleis 1–4, Hermannplatz U7 + U8), plus the bus bays of Hardenbergplatz (Zoo) that share lines. On the iPhone a bus pair in one marker hid where each stop is, so bus stops are left out of the rule (user decision 2026-11-10). At Alexanderplatz the U8 platforms stay apart from U2/U5 (> 60 m). |
| 33 | **Alert sources (Phase 8 research, PROGRESS open question #2).** (a) Our GTFS-RT feed has **no Alerts** (#16) and its page lists no alerts feed. (b) "VBB-Verkehrsmeldungen als Open Data" on vbb.de points to VBB's **HAFAS REST API** (`unternehmen.vbb.de/digitale-services/api/`, docs `opendatavbb.github.io/hafas-api-doku`): service **`himsearch`** returns HIM messages (construction, disruptions, detours, stop/line notes) as JSON or XML with `id`, `act`, `head`, `text`, `category` / `messageCategory`, `priority`, `company`, start/end and `modDate`/`modTime`, validity periods (`event[]`, `channel[]`), affected lines (`affectedProduct[]`) and stops (`affectedStops.StopLocation[]` with `extId`); filters by line, stop, period, bounding box, priority, category. `trip` can add messages per connection (`trafficMessages`). (c) **Live since 2026-11-30** (checked 2026-12-18, docs "Stand 02.12.2026"): the move to `vbb.hafas.cloud/api/fahrinfo/latest` is complete ("abgeschlossen"); `/latest` is now dialect **2.53**, `/previous` is 2.49 (kept for a while, "keine Dauerlösung"); versioned paths (`/2.53/`) return 404, so only `/latest` and `/previous` exist. Demo system: `vbb.demo.hafas.cloud/api/fahrinfo/latest`. The test message is gone and real HIM messages are connected ("Störungsmeldungen … angeschlossen"; the docs cite 488 messages for 2026-12-02…09). Per the docs, 2.53 dropped the `himsearch` parameters `affectedJourneyMode` and `affectedJourneyStopMode`. We have not seen real messages ourselves yet. (d) **Access:** e-mail to api@vbb.de with a short project description → demo `accessId` (no prior acceptance needed). Production: form on `…/api/zugang-produktivsystem/` (current demo id, intended use, services, requests per day and at peak) plus its conditions: no warranty on data, no claim to access, efficient requests, VBB may deactivate keys temporarily, **name VBB as data source** (e.g. in the imprint). Tiers: Demo, Privat ("nicht öffentlich zugänglich, es fließt kein Geld"), Öffentlich (anything used beyond one's own household, commercial or not). Limits per key and service per hour (demo / private / public): `himsearch` 12 / 30 / 60 (VBB recommends polling it every 5–15 min), `departureBoard` 65 / 300 / 3000; they are "eine erste Richtlinie" and must not be bypassed with several keys. The key is personal and must not ship in browser or app code (fits rule 6: backend only). **No fees and no data licence stated** for the API (docs CC BY 4.0, GTFS-RT CC BY 4.0); both asked in the access e-mail. Unfiltered queries can be several MB → always filter (bbox / lines). (e) IDs: stops as 9-digit `900…` numbers or DHID (`de:11000:900100003`, pole `…:2:52`) — DHID matches our station/pole ids (#2); lines as `de:VBB:11000000|Tram|M4:` (no GTFS `route_id`, match by line name + mode). (f) Other sources: elevator outages as RSS from brokenlifts.org (SOZIALHELDEN e.V., linked by VBB, licence not stated); BVG and S-Bahn Berlin publish no documented feed (community tools scrape their sites or use the unofficial `v6.vbb.transport.rest`, which sits on the app API with no agreement with VBB and has had its servers blocked before: not a basis for us); DB RIS not checked. | vbb.de, unternehmen.vbb.de (digitale-services, api, zugang-produktivsystem, datensaetze), opendatavbb.github.io/hafas-api-doku, production.gtfsrt.vbb.de | 2026-11-17, (c)(d) updated 2026-12-18 |
| 34 | **Berlin toilets and drinking fountains (task 9.0).** Geoportal Berlin WFS 2.0 (`https://gdi.berlin.de/services/wfs/toiletten`, type `toiletten:toiletten`; `…/wfs/trinkwasserbrunnen`, type `trinkwasserbrunnen:trinkwasserbrunnen`), `outputFormat=application/json&srsName=EPSG:4326` gives GeoJSON Points in WGS84; licence Datenlizenz Deutschland – Zero 2.0, no access restrictions (GetCapabilities). Responses have **no ETag / Last-Modified** (`Cache-Control: no-store`) → SHA-256, but **not of the whole body**: every answer carries the request time as top-level `"timeStamp"` (two calls 2 s apart differ only there; found on the live stack in task 9.3, where every run looked changed), so the importer hashes the `features` array only. **Toilets:** 525 (290 KB), all Points, all inside the scope bbox, feature id `toiletten.<fid>`, 523 distinct addresses. `symbol`: WC 500, Pissoir 14, "WC (bei Veranstaltungen)" 11. `oeffnungszeiten` free text, 90 distinct: "24h" 330, null 41, the rest weekday ranges in many spellings ("Mo-Sa 07:00-22:00 So 10:00-22:00", "6-20 Uhr", seasonal ranges, "Öffnungszeiten Kiosk") → no reliable "open now". Event/funeral only: "bei Veranstaltungen" (7, Olympiastadion incl. pissoirs) and "Mit Schlüssel während Trauerfeiern" (9, cemeteries). `nutzungsentgelt` euro: 0 ×323, 0.5 ×177, 1 ×19, 2 ×1, 0.2 ×1, null ×4. `zahlungsart`: null 344, "Karte/App" 170 (no cash), Bar 8, mixed 3. `barrierefrei` ja 367 / nein 116 / null 42; `barrierearm` ja 372 / nein 49 / null 104; `wickeltisch` ja 137 / nein 333 / null 55. `betreiber`: Wall GmbH 341, Bezirk 97, 35 others. **Fountains:** 242 (116 KB), all Points inside the bbox, id `trinkwasserbrunnen.<nummer>`. `informationen` always "Betriebszeit: Mai bis Oktober, Link: …" (3 whitespace variants) → season May–October for all. `einschraenkungen` null 234, out of service 8 (repair 6, construction 2). `trinkbrunnenart` Kaiser 176, Bituma 42, Botsch 20, other 4; `baujahr` mostly 2018–2024. **Density** (nearest feature from a 0.01° × 0.006° grid): inside the S-Bahn ring (13.29–13.47 E, 52.47–52.56 N) toilets median 338 m, p90 768 m, 21 % of points have none within 590 m (the `/v1/nearby` search radius); fountains median 552 m, p90 1.2 km, 47 % none. Whole bbox (includes Brandenburg) far sparser (82 % / 90 % none). Wedding: 2 toilets (nearest 291 m), 3 fountains (172 m); Alexanderplatz: 4 toilets (16 m), 0 fountains (nearest 633 m). | WFS GetCapabilities/GetFeature, field profile and grid script (throwaway, scratchpad) | 2026-11-18 |
| 35 | **GTFS-RT terms update (2026-12-14).** The provider page and its Atom feed announce, from 2026-12-14: the rate limit applies to a whole **IPv6 /64** subnet, and requests without compression get **2 req/min** (compressed: still 7 req/min, #20). Still no VehiclePositions and no other feed listed. Our poller always sends `Accept-Encoding: gzip` and stays at ≤ 6/min, so nothing changes for it; behind a shared IPv6 /64 (e.g. a later server) other users count against the same limit. | provider page + `news.atom.xml` | 2026-12-17 |
| 36 | **Shapes (task 11.0).** `shapes.txt` 183 MB: **15,509 shapes, 5,987,288 points** (median 316 per shape, max 3,308); 15,454 distinct geometries (almost no duplicates); every trip has a `shape_id`, every shape is used. **No `shape_dist_traveled`** in `shapes.txt` or `stop_times.txt` (columns absent). Point spacing p10/50/90/99 = 3.5 / 27 / 132 / 577 m; 4 % zero-length segments. Poles vs. their trip's shape (1 % sample of trips, projection onto the polyline): median distance ≤ 2 m for every mode, p99 bus 18 m, tram 28 m, S-Bahn 11 m, U-Bahn 10 m, regional 94 m; > 50 m: bus 115 of 40,581 stops (max 4.5 km), tram 15 of 8,497, S-Bahn 6 of 2,443, U-Bahn 0. Projecting each stop to its **nearest** point runs backwards on loops: 13 of 137 sampled S-Bahn trips (ring), 40 of 1,704 bus trips. Shape ends lie 7 m (median) / 193 m (p99) from the first/last stop. ⇒ stop positions along a shape by **sequential** projection (search forward from the previous stop), straight-line fallback when a pole is far from the line; simplify the lines on import (6 M points). | one-off probe on the current static zip (downloaded 2026-12-17, sha256 `1b7a4af0…24932`; script in the session scratchpad, not kept) | 2026-12-17 |
| 37 | **Scheduled dwell (task 11.0).** Intermediate stops, arrival ≠ departure: bus 0.5 % of 3.67 M, tram 0.8 %, **U-Bahn 1.4 %**, **S-Bahn 96.7 %** (p50 30 s, p90 48 s, p99 198 s), regional 73 % (p50 60 s). Times with seconds: S-Bahn 94 %, U-Bahn 51 %, bus 5.5 %, tram 2.3 %, regional 0 %. Longest average S-Bahn dwell (Compose db, feed of 2026-11-30): Springpfuhl 79 s, Treptower Park 76 s (23 % of stops ≥ 2 min), Westkreuz 72 s, Gesundbrunnen 63 s, Ostkreuz 60 s, Alexanderplatz 59 s. `pickup_type = 1` only on 5,383 bus stop times, `drop_off_type = 1` on 2,959. ⇒ bus, tram and U-Bahn need an assumed dwell; S-Bahn and regional bring theirs. | same probe; SQL on `gtfs.stop_times` × `trip_info` × `routes` | 2026-12-17 |
| 38 | **Realtime times are whole minutes; held vehicles show up as departures pushed later (task 11.0).** 12 live samples 30 s apart, Thursday 2026-12-17 21:27–21:32 UTC (22:27–22:32 Berlin), plus the 5 of 2026-11-08: arrival and departure are both set on > 99 % of intermediate stop updates; times with seconds are rare (S-Bahn 39 of 58,286, U-Bahn 0 of 2,109, bus 5 %), even where the schedule has seconds. Predicted dwell (departure > arrival) S-Bahn 50 % (schedule: 97 %, rounding to the minute eats it), U-Bahn 1.7 %, tram 1.6 %, bus 3.7 %; realtime dwell longer than scheduled ≈ 1 % (S-Bahn 637, bus 171). Between consecutive feeds a running trip's next departure is unchanged in ≥ 90 %; changes come in **60 s steps** (p99 +60 s; regional +360 s). Vehicles whose departure was due before the next feed and moved past it (held at the stop): 10 in 5.5 min, e.g. tram at S+U Friedrichstr. pushed 2 min, buses 1 min; a few jumps of 26–88 min are disposition changes. Passed stops stay in the update with past times. ⇒ a predicted departure in the future means "still at the stop", so holds appear with up to one feed + one app refresh of lag, in minute steps; positions can be off by ±30 s from rounding; a zero predicted dwell needs the assumed one. | `gtfsexplore record -n 12 -interval 30s` + one-off Go test on `realtime.Parse` (deleted) | 2026-12-17 |
| 39 | **Snapshot gaps for paths (task 11.0).** The window (§3.6) holds departures at in-scope poles only, without a trip's last stop (arrival only) and without `pickup_type = 1` stops (#37: 0.15 % of bus stop times). ⇒ the vehicle builder needs the last stop's arrival (every trip) and may meet a previous stop outside the scope bbox at the Berlin border (start the path at the first in-scope stop). | ARCHITECTURE §3.2, #37 | 2026-12-17 |
| 40 | **Stops on simplified shapes (task 11.5).** On the Wedding subset (feed 2026-11-05) sequential projection places every stop of the 40 golden vehicles' trips; 2 bus trips (142, 221) start at a pole more than 100 m from their shape's first point, so their first leg went straight until the first/last stop may take the line's end within 300 m. Then 161 of 161 legs have a line, 122 bend between the stops, none is longer than 3 × the straight distance + 500 m (S41/S42 ring trips included). Full feed 2026-12-18 live: every leg at Wedding (135) and Alexanderplatz (148) has a line. ⇒ the end-stop rule in §3.8. | `TestVehiclesProviderWays`, provider golden; `/v1/nearby` on the Compose stack | 2026-12-18 |

All Phase 1 **(verify)** items are answered. Fixtures: `backend/testdata/gtfsrt/` and `backend/testdata/gtfs/` (READMEs there).

## 8. Go in-memory types (reference)

`transit/departures` (tasks 2.2, 2.3). The loader returns a `Window`; the builder publishes a `Snapshot`.

```go
type Departure struct {
    TripID       string
    ServiceDate  ServiceDay // {Year, Month, Day}; with TripID the trip instance realtime refers to
    StopID       string
    StopSequence int32
    RouteID      string
    DirectionID  int16      // NoDirection (-1) if the feed has none
    Headsign     string     // direction key = pole_directions.headsign
    StopHeadsign string     // what the vehicle shows at this stop; "" if none
    Scheduled    time.Time  // departure, Europe/Berlin
    Arrival      time.Time  // zero: same as Scheduled (task 11.1)
    NoPickup     bool       // last stop or pickup_type 1: not on departure boards (task 11.1)
}

// Immutable once published (ADR-0005); read without locks.
type Snapshot struct {
    Version     uint64    // +1 per snapshot, starts at the process start time in Unix ms
    GeneratedAt time.Time
    ScheduleID  int64     // OID of the live gtfs schema the departures come from
    From, To    time.Time // window covered, half-open
    // unexported: one array grouped by pole; Departures(stopID) returns a
    // pole's boardable departures sorted by time, Len(), Stops();
    // NoPickup(stopID) the others; Trip(TripKey) a trip instance's stop
    // times by stop_sequence (task 11.1)
}
```

Planned:
- Line, mode and colour are per route (`route_id`). Task 2.4 decides where they are looked up.
- `transit/realtime` (task 4.2): `Parse(body) (*State, ParseStats, error)` and `Store` (`Apply` is the poller's handler, `Current()` lock-free).

```go
type TripKey struct { TripID string; ServiceDate departures.ServiceDay } // start_date
type Event struct { Time time.Time; Delay int32; HasDelay bool }      // realtime iff HasDelay (§7 #18)
type StopUpdate struct {
    Sequence int32 // NoSequence (-1) if none
    StopID   string
    Skipped, NoData bool
    Arrival, Departure Event
}
type TripUpdate struct {
    Key TripKey; RouteID string; Canceled bool
    Delay int32; HasDelay bool // TripUpdate.delay
    Updated time.Time          // TripUpdate.timestamp
    Stops []StopUpdate         // feed order (increasing stop_sequence)
}
// Immutable once built; Trip(key), Len(), Keys().
type State struct { FeedTime time.Time /* header.timestamp */; trips map[TripKey]*TripUpdate }
```

- Realtime fields of `departures.Departure` (task 4.3, set by `realtime.Merge`): `Delay int32` (seconds), `Realtime bool` (a delay, own or propagated), `Cancelled bool`; `Predicted()` = Scheduled + Delay when Realtime. Since task 11.1 also `ArrivalDelay int32` (the arrival event's delay, else Delay) and `PredictedArrival()`. Since task 4.4: `Snapshot.RealtimeFeedTime` (header.timestamp of the merged feed, zero without realtime) and departures inside a pole ordered by `Predicted()`. API: realtime departures get `predicted` (scheduled + delay, Berlin offset), `delaySeconds` and `source: realtime`; `cancelled` from the trip; `realtimeAgeSeconds` = now − `RealtimeFeedTime`.

## 9. Mobile core types (reference)

Generated API types are the source; `src/core` adds derived values only:

```ts
type EffectiveDeparture = Departure & {
  effectiveAt: number;          // epoch ms: predicted ?? scheduled
  minutesLeft: number;          // computed from now
  label: string;                // "now" | "3 min" | "14:52"
};
```

Display rules: `< 1 min` → "now"; `≤ 59 min` → "N min"; `≥ 60 min` → clock time `HH:mm`. Cancelled → struck through, not counted as "next".

Realtime state (task 4.5, `src/core/realtime.ts`): `departureCell` gives each upcoming departure `{ label, state, delay }`. `state`: `cancelled` if `cancelled` (wins over everything); `scheduled` if `source = "scheduled"` or `delaySeconds` is null; else by `delayMinutes = trunc(delaySeconds / 60)` → `late` (> 0, delay "+N"), `early` (< 0, delay "−N"), `onTime` (0, no delay text: under a minute late or early).

Details (`src/core/time.ts`, `src/core/departures.ts`, task 3.1):
- Minutes are rounded down: 1 min 59 s left → "1 min".
- The clock time is taken as written in the timestamp (`14:52` from `…T14:52:00+01:00`), i.e. Berlin time whatever the device's timezone; no Intl timezone data needed.
- A departure is gone one minute after its effective time (GTFS times are whole minutes: a train due 14:32 leaves during 14:32 and shows "now" until 14:33).
- Timestamps without seconds or offset are rejected (would be read as device time); such a departure is dropped.
- Upcoming departures are ordered by effective time (a late train can fall behind the next one); equal times keep the API order.

## 10. Future layer: alerts (Phase 8, design sketch only)

```
Alert {
  id, sources[]            // e.g. ["vbb-verkehrsmeldungen", "hafas"]
  severity                 // info | warning | severe
  cause, effect            // GTFS-RT ServiceAlert vocab where possible
  activePeriods[]          // {start, end?}
  informed[]               // {routeId?, line?, stopId?}
  header, description      // localized {de, en?}
  updatedAt
}
```
De-duplication: same informed entity + overlapping period + similar header → merge, union of `sources`.

Source found (§7 #33): VBB HAFAS `himsearch` (one source covering BVG, S-Bahn and the other operators, so de-duplication across sources may not be needed at first). Mapping sketch: `id` ← HIM `id`; `severity` ← `priority`; `cause`/`effect` ← `messageCategory` (mapping to be checked on real messages; live since 2026-11-30, not seen by us yet); `activePeriods` ← `event[]`; `informed` ← `affectedProduct[]` (line name + mode) and `affectedStops` (DHID); `header`/`description` ← `head`/`text`; `updatedAt` ← `modDate`/`modTime`. Polled by the backend only (rule 6), filtered to the scope bbox.
