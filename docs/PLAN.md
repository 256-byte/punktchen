# Plan

> Phases are done **in order**. A phase is complete only when all its acceptance criteria pass.
> Task IDs (e.g. `1.3`) are referenced in `docs/PROGRESS.md` and commit messages (`[1.3] import stop_times`).

## Phase 0 — Skeleton & tooling

Goal: an empty but complete, runnable, tested project.

| ID | Task | Acceptance criteria |
|---|---|---|
| 0.1 | Repo layout as in CLAUDE.md §4, `.gitignore` (data dirs, `.env`, node_modules, build output), `.editorconfig`, MIT `LICENSE`, short `README.md` (what/why/how to run) | Tree matches CLAUDE.md §4 |
| 0.2 | `docker-compose.yml`: `db` (postgis/postgis, current stable major, volume, healthcheck) + `backend` (multi-stage Dockerfile, distroless/alpine runtime). `.env.example` with all `PUNKTCHEN_*` vars | `docker compose up -d` → both healthy |
| 0.3 | Go module, `cmd/server`, `internal/config` (env parsing + validation, fails fast), `internal/platform` (slog JSON logger, pgx pool, graceful shutdown on SIGTERM, metrics server) | Server starts, logs config summary (no secrets), shuts down cleanly |
| 0.4 | `golang-migrate` wired; migration `0001` creates `meta` schema + `feed_imports`; enable PostGIS extension | Migrations run on startup; idempotent |
| 0.5 | `api/openapi.yaml` v0: `/v1/health`, `/v1/layers`, `/v1/nearby`, `/v1/stations/{id}` with schemas from DATA_MODEL §5. `oapi-codegen` via `go generate`; `/v1/health` implemented, others return 501 | `curl localhost:8080/v1/health` → 200 JSON |
| 0.6 | `sqlc` config + one trivial query; `go generate ./...` runs both generators | Generation is reproducible |
| 0.7 | Expo app (latest SDK, TypeScript strict, Expo Router) in `mobile/`; ESLint (with rule: `src/core` must not import react/react-native/expo), Prettier, Vitest for `src/core`, jest-expo for components; `npm run gen:api` with openapi-typescript | `npm run typecheck && npm run lint && npm test` pass; app opens in Expo Go on iPhone |
| 0.8 | API base URL config for mobile (`EXPO_PUBLIC_API_URL`), doc in README: find PC LAN IP, Windows Firewall inbound rule for 8080, phone on same Wi-Fi | App shows `/v1/health` result on screen on the real iPhone |
| 0.9 | GitHub Actions: `backend` (go vet, golangci-lint, go test with Docker), `mobile` (typecheck, lint, test), `contract` (regenerate → fail on git diff) | All green on a PR |
| 0.10 | Fill CLAUDE.md §5 commands with the real ones | Commands copy-paste work on Windows PowerShell |

## Phase 1 — Static GTFS

Goal: a correct, swappable schedule database with derived tables.

| ID | Task | Acceptance criteria |
|---|---|---|
| 1.1 | **Data exploration.** Script/test (not shipped) that downloads the feed and prints: file sizes/row counts, sample stop IDs (station/pole), route_type histogram, direction_id null ratio, max departure_time, ring line headsigns, platform_code coverage. Also record ~5 GTFS-RT samples (15 s apart) into `backend/testdata/` (if < 5 MB, else a trimmed version). | Findings written to DATA_MODEL §7, all **(verify)** items answered |
| 1.2 | Downloader: conditional GET when the server sends `ETag`/`Last-Modified`, otherwise download + SHA-256 compare (the default URL sends neither, DATA_MODEL §7 #15); writes `meta.feed_imports` | Unchanged file → status `skipped`, no import started. Tests with a fake HTTP server cover both paths (304, and same SHA-256 without validators) |
| 1.3 | Streaming CSV → `gtfs_staging` via `CopyFrom`; times parsed to seconds; geometry column | Full import finishes; row counts logged; memory stays < 500 MB |
| 1.4 | Indexes + `in_scope` flag from bbox config | Count of in-scope poles and stations (grouped as in DATA_MODEL §3.4) plausible (Berlin) and documented in §7 |
| 1.5 | Derived tables: `stations` (grouping by `parent_station`, else DHID prefix; name, centroid, modes), `service_dates`, `pole_directions` (terminal/origin logic, loop trips, `is_ring`). Plus a real-data static subset fixture around U Wedding (cut with `gtfsexplore`, < 5 MB) that matches the GTFS-RT fixtures | Tests on a tiny hand-written fixture GTFS cover: weekday service, added/removed dates, trip after 24:00, terminal detection, loop trip not terminal at its origin, pole without `parent_station` grouped by DHID prefix. On the Wedding subset: bus poles `::3`–`::8` belong to station `de:11000:900009104` |
| 1.6 | Sanity checks + atomic schema swap (ADR-0004) | Integration test: failed import leaves old data readable; successful import swaps with zero failed reads during swap |
| 1.7 | Scheduler: daily import at configured time + import on empty DB at startup; dev endpoint `POST /internal/import` | Manual trigger works; logs + metrics emitted |
| 1.8 | sqlc query: poles within radius of point (PostGIS `ST_DWithin`), grouped by station | "Wedding 500 m" (52.5427, 13.3660) returns S+U Wedding as **one** station including its bus poles, and S Wedding/Martha-Ndumbe-Platz (`de:11000:900008103`) as a separate station; < 20 ms |

## Phase 2 — Schedule-based API

Goal: real `/v1/nearby` from the schedule only. API is layer-based from day one.

| ID | Task | Acceptance criteria |
|---|---|---|
| 2.1 | `internal/layer`: `Provider` interface, registry, `NearbyQuery`, composition of multi-layer responses | Unit tests with a fake provider |
| 2.2 | `transit/departures`: schedule window loader (service dates, ≥ 24:00 handling up to 32 h on the previous service day, DST-safe) | Tests: trip at 24:30 on service day D appears on calendar day D+1 00:30; trip at 31:17 on D appears on D+1 07:17; DST switch day fixture |
| 2.3 | Snapshot type + builder (schedule only for now) + `atomic.Pointer` publish + version counter | Race detector clean under concurrent reads |
| 2.4 | Transit provider: build features (station → poles → directions → next 3 departures), terminal rule, mode mapping from `route_type` (rail replacement buses stay `bus`), colours: `route_color`, else VBB line colour list (`linienfarben`), else null | Golden JSON test for the Wedding fixture area |
| 2.5 | `/v1/nearby`, `/v1/stations/{id}`, `/v1/layers` handlers; validation; error format | Contract tests: responses validate against openapi.yaml |
| 2.6 | Spot check vs. official VBB departures for 5 stops (manual, documented in PROGRESS) | Scheduled times match |

## Phase 3 — Mobile MVP

Goal: see live-counting pins around you on the iPhone.

| ID | Task | Acceptance criteria |
|---|---|---|
| 3.1 | `src/core`: time/countdown/labels, effective departure, staleness, fetch policy (pure functions) | Vitest coverage ≥ 90% for `src/core` |
| 3.2 | API client (openapi-fetch) + TanStack Query hook `useNearby` with ETag/`If-None-Match` | 304 keeps previous data (test with mocked fetch) |
| 3.3 | Location: permission flow, last known position, movement threshold | Denied permission → friendly screen with "use map center" fallback |
| 3.4 | Map screen: `react-native-maps`, follows user on open, layer registry (§4.4 ARCHITECTURE) | Map centers on user on app start |
| 3.5 | Transit layer: pole markers with next departure per direction (line badge + headsign + countdown), global 1 s ticker, minute-level re-render | Markers update without visible jank on iPhone 15 |
| 3.6 | Station sheet (`@gorhom/bottom-sheet`) with all poles/directions/next departures | Tap marker → sheet; swipe to dismiss |
| 3.7 | Attribution "Data: VBB (CC BY 4.0)" visible on map | Visible |

## Phase 4 — Realtime

| ID | Task | Acceptance criteria |
|---|---|---|
| 4.0 | **Realtime coverage check.** Weekday daytime samples (morning, noon, evening) with `gtfsexplore coverage`: share of trips per mode that have real `delay` values (DATA_MODEL §7 #18, #19). Decide whether an additional realtime source is needed for BVG U-Bahn/tram (if yes: ADR first, user approval) | Numbers in DATA_MODEL §7; decision in PROGRESS |
| 4.1 | GTFS-RT poller: interval, `If-None-Match`, gzip, timeout, backoff, metrics; never > 7 req/min (provider limit since 2026-11-02); User-Agent with project name + repository URL | Unit test with fake server: 304 path, error/backoff path |
| 4.2 | Parser → trip-instance state (latest wins), using recorded testdata; an empty feed with a stale header is "no data" and keeps the last state | Golden tests on recorded feeds incl. `vbb-empty-stale.pb` |
| 4.3 | Merge rules (ARCHITECTURE §3.4): stop match (`stop_id`, else `stop_sequence` for bare station numbers), delay propagation, cancellations, skipped stops, `source` flag (`realtime` only for events with `delay`) | Table-driven tests for each rule |
| 4.4 | Rebuild snapshot on RT change; `realtimeAgeSeconds` from `header.timestamp`; health `degraded` when the feed is > 2 min old | Killing upstream (fake) → degraded, schedule still served; stale empty feed → degraded |
| 4.5 | Mobile: show delay (e.g. +2), realtime vs scheduled indicator, cancelled style | Visible on device |
| 4.6 | Metric `punktchen_rt_match_ratio` + note in PROGRESS of observed ratio | Ratio observed and documented |

## Phase 5 — Traffic & cache

| ID | Task | Acceptance criteria |
|---|---|---|
| 5.1 | Geohash cell snapping + radius expansion (ADR-0006) | Unit tests: users 50 m apart in same cell get identical response |
| 5.2 | LRU cache keyed by `(layers, cell, radiusBucket, providerVersions)`, TTL safety net, metrics | Load test: 1000 req for one cell → 1 build |
| 5.3 | ETag/304 end-to-end, gzip | `curl` with `If-None-Match` → 304 |
| 5.4 | Mobile fetch policy wired (foreground, 150 m, earliest passed, 30 s age, 10 s min, backoff) | Dev log shows request count per minute ≤ policy |
| 5.5 | Document numbers (requests/min client, cache hit ratio) in README "Performance" section | Present |

## Phase 6 — Offline & resilience

| ID | Task | Acceptance criteria |
|---|---|---|
| 6.1 | Persist query cache (AsyncStorage persister), render persisted data instantly | Cold start shows last data without spinner |
| 6.2 | Staleness UI ("updated X ago", dimming, offline banner) | Airplane mode test documented |
| 6.3 | Drop past departures locally; keep countdown running | Correct after 10 min offline |

## Phase 7 — UI polish

| ID | Task | Acceptance criteria |
|---|---|---|
| 7.1 | Design tokens (colors, type, spacing), light/dark mode | Consistent in both modes |
| 7.2 | Marker clustering / zoom-based detail level | Usable at Alexanderplatz density |
| 7.3 | Ring lines ⟳/⟲, terminal display (only return direction) | Correct at Wedding (S41/S42) and a terminal stop |
| 7.4 | 3D pitch toggle, buildings | Works on iOS and Android |
| 7.5 | Empty/error states, haptics, accessibility labels | VoiceOver reads marker content |
| 7.6 | README screenshots/GIF, architecture diagram | Portfolio-ready README |
| 7.7 | Marker rows ordered by next departure (added 2026-11-10, user request) | Soonest on top ("now", "10 min", "21:44"), order follows the clock; the shown rows are the soonest ones (changed 2026-11-17 after a user report: before, which directions were shown stayed as in 7.2) |
| 7.8 | Combined stop popup: both directions of one stop in one marker, sections with a divider (added 2026-11-10) | At street zoom: S+U Wedding S-Bahn Gleis 1+2 one marker, U Leopoldplatz U6+U9 one marker, bus pairs sharing a line one marker; S and U Wedding never merged, Gerichtstr. 247/M27 stay apart; other zoom levels unchanged |
| 7.9 | Markers never overlap: pushed aside when zoomed out, back in place when zoomed in (added 2026-11-10) | No overlapping bubbles at Alexanderplatz density at any zoom; each displaced bubble still points to its stop |
| 7.10 | Mode icons (S, U, tram, bus) next to the stop name in every marker, own drawings (added 2026-11-10) | Correct icons at every zoom level, cluster headers list all modes of the merged stops |

## Phase 9 — Amenities: public toilets and drinking fountains (added 2026-11-18, ADR-0010)

Goal: toilets and drinking fountains near the user on the map, from Berlin open data. Runs before Phase 8 (alerts wait for VBB's API switch on 2026-11-30 and an API key; user decision 2026-11-18).

| ID | Task | Acceptance criteria |
|---|---|---|
| 9.0 | **Data exploration.** Both WFS datasets: field values, counts, coordinates, density vs. the nearby radius, opening-hours formats, season text | Findings in DATA_MODEL §7 #34; ADR-0010 accepted by the user |
| 9.1 | Migration: schema `amenities` (`toilets`, `fountains`: typed columns + `geography(Point)` + GiST); sqlc queries (replace a dataset in one transaction, nearby with the min-results rule) | Migrations idempotent; query test: within radius, filled up to 3 within 2 km, nearest first |
| 9.2 | `internal/amenities`: WFS download (User-Agent, gzip, SHA-256 skip, `meta.feed_imports`), parse GeoJSON → rows (mapping incl. `eventOnly`, `open24h`, `kind`, season, `outOfService`), sanity checks, atomic replace; recorded fixtures in `backend/testdata/amenities/` | Tests with a fake server: changed → replaced, same SHA-256 → skipped, failed check / bad JSON → old rows kept; mapping tests on the real fixtures |
| 9.3 | Scheduler: import at startup when empty + daily (config `PUNKTCHEN_AMENITIES_IMPORT_TIME`, default 04:15); dev endpoint triggers it too; metrics | Manual trigger works; logs + metrics |
| 9.4 | Contract-first: `ToiletsLayer`, `FountainsLayer` in `api/openapi.yaml`; two providers registered; `/v1/layers` lists them; attribution | Contract tests validate `/v1/nearby?layers=transit,toilets,fountains`; version changes only on a new import; cache/ETag tests per layer |
| 9.5 | Mobile: layer switches (toilets, fountains), icon markers in the overlap layout, detail sheet (hours, fee, payment, accessible, changing table; event-only note; fountain season / out-of-service greyed with the reason), light/dark | Jest tests for markers and sheets; checked on the iPhone |
| 9.6 | Docs: README, ARCHITECTURE (§3.5, §4.4), DATA_MODEL §5 | Present |

## Phase 10 — Map look: satellite 3D and snow (added 2026-11-19)

Goal: a photographic 3D Berlin and a snow effect on the map, with no new data source and no backend change. Uses what the map SDKs already offer: Apple's flyover imagery on iOS (`mapType` `hybridFlyover`), Google's satellite imagery on Android. The snow is a screen-space particle layer above the map, not inside the 3D scene (neither Apple Maps nor react-native-maps lets us draw into it). No ADR needed: same map library, no new component on the backend. Weather-driven snow and our own Berlin imagery or 3D data are under "Later".

| ID | Task | Acceptance criteria |
|---|---|---|
| 10.0 | **Spike on the iPhone.** `satelliteFlyover` vs. `hybridFlyover` in Berlin (coverage, labels, 3D at our pitch camera, frame rate, dark mode); marker legibility on photo imagery; Android equivalent (`satellite` / `hybrid`, no flyover). Snow prototype: Reanimated only vs. `@shopify/react-native-skia` (works in Expo Go SDK 58?), particle count vs. frame rate | Findings + chosen map type and renderer in the PROGRESS session log; a new dependency only with the measured reason |
| 10.1 | Map style switch "Map / Satellite" next to "3D". `src/core`: pure `mapTypeFor(style, platform)`; choice kept across launches (AsyncStorage, like the persisted query cache); markers readable on imagery (border/shadow tokens, both themes); Apple/Google attribution stays visible | Vitest for the mapping; Jest: the switch sets the `mapType` prop and the choice survives a restart; iPhone: Brandenburger Tor and Alexanderplatz in 3D satellite, markers readable, taps work |
| ~~10.2~~ | **Dropped 2026-12-17 (user, after trying the 10.0 prototype: the effect did not look good).** Snow overlay: switch "Snow" (default off). `src/core`: pure particle model (spawn, fall, drift, wrap; seeded RNG, fixed time step, density per screen area); renderer in `src/ui` with `pointerEvents="none"`; off with Reduce Motion; paused in the background and when the app is not focused | Vitest for the model (deterministic steps, density, wrap), core coverage stays ≥ 90 %; Jest: overlay does not catch touches, absent with Reduce Motion; iPhone: smooth while panning, marker taps and the sheet still work, no noticeable battery drain in 10 min |
| 10.3 | Docs: README (screenshot satellite 3D), ARCHITECTURE §4 map screen | Present |

## Phase 11 — Approaching vehicles on the map (added 2026-12-17, ADR-0011)

Goal: the vehicles that will soon reach the stops around the user move on the map. VBB publishes no vehicle positions (DATA_MODEL §7 #16), so positions are **estimated** from the trips' predicted stop times (schedule + realtime) and sent as timed paths; the app animates them. Straight lines between stops first, real paths from `shapes.txt` after. ADR-0011 accepted 2026-12-17: 1 km area, timetable-only vehicles dimmed, U-Bahn drawn normally.

| ID | Task | Acceptance criteria |
|---|---|---|
| 11.0 | **Data exploration.** `shapes.txt`: distinct shapes, points per shape, duplicates, `shape_dist_traveled` in `shapes` and `stop_times`, trips without `shape_id`, distance of poles to their trip's shape (per mode). Time resolution (whole minutes?) of static and realtime times; share of stops with arrival ≠ departure per mode (scheduled dwell, e.g. hubs, timing stops); realtime: are arrival and departure both set per stop, does a held vehicle's predicted departure creep later feed by feed, how often a running trip's times change between feeds. Snapshot: what the window lacks for a trip's path (last stop, `pickup_type = 1`) | Findings in DATA_MODEL §7; dwell model for 11.1 decided from them |
| 11.1 | `transit/vehicles`: pure builder from a snapshot + pole coordinates → timed paths (straight lines) for the approaching trips of a circle (rules in ADR-0011 §3: horizon, "just left", cap, order, cancelled out, skipped stops left out, realtime flag); last stop / non-pickup stops added where the window lacks them, path starts at the first in-scope stop (DATA_MODEL §7 #39). **Dwell** (§7 #37, #38): use predicted arrival → departure when they differ; when equal, the vehicle arrives an assumed dwell earlier and leaves at the time (config per mode, start: bus 15 s, tram 20 s, U-Bahn 25 s, S-Bahn 30 s, regional 60 s), at most half of the travel time from the previous stop; waits at its first stop until departure | Table-driven tests: delay, early, cancelled, skipped stop, trip not started yet, trip ending in the area, ring line passing twice, times after 24:00 and across DST; golden test on the Wedding fixture |
| 11.2 | Contract-first: `VehiclesLayer` in `api/openapi.yaml`, `vehicles` provider registered, version = snapshot version, attribution; DATA_MODEL §5 | Contract tests validate `/v1/nearby?layers=transit,vehicles`; ETag/cache tests; response size with and without vehicles measured (Wedding, Alexanderplatz) |
| 11.3 | **Mobile spike + core.** `src/core/vehicles.ts`: position and heading on a timed path at a time (moving, dwelling, before start, after end); renderer spike on the iPhone: 40 moving markers, `AnimatedRegion` vs. Reanimated-driven, update rate vs. frame rate | Vitest for the core (coverage ≥ 90 % kept); chosen technique with measured numbers in the PROGRESS session log; a new dependency only with the measured reason |
| 11.4 | Mobile `vehicles` layer: vehicle marker (mode, line colour and name, direction), "Vehicles" switch, timetable-only vehicles drawn differently, "estimated positions" note, Reduce Motion, paused in the background, above the departure bubbles (a vehicle waiting at its stop sits under that stop's bubble; user decision 2026-12-18), light/dark | Jest tests (marker, switch, Reduce Motion); iPhone: vehicles approach and pass the stops at Wedding and Alexanderplatz, smooth while panning, marker taps and the sheet still work |
| 11.5 | Real paths: import `shapes` with the static feed (staging + swap), simplified lines + stop positions along them (as 11.0 decided); builder cuts path pieces from the shapes, straight-line fallback | Import time and DB size on the full feed in PROGRESS; integration test on the real Wedding subset (paths follow the streets, fallback for a trip without shape); iPhone: buses follow the streets |
| 11.6 | Docs: README (GIF of moving vehicles), ARCHITECTURE (§3 vehicles, §4.4 layer, §4.5 moving markers) | Present |

## Later (not scheduled — needs user approval + ADR before starting)

- **Our own Berlin imagery / 3D:** Geoportal Berlin DOP20 orthophotos (dl-de/zero-2.0) as a tile overlay through our backend, LoD2 buildings or the textured Berlin 3D mesh (OBJ); would mean MapLibre or a 3D engine instead of Apple/Google maps.
- **Phase 8 — Alerts layer:** research VBB Verkehrsmeldungen open data (format/terms) → first adapter → normalized `Alert` → de-dup across sources (HAFAS remarks, DB RIS) → ⚠︎ in UI.
- Elevator status layer (BVG, DB FaSta).
- SSE `/v1/stream` for pushing only changes.
- Widgets & Live Activities (`expo-widgets`, needs development build).
- Server deployment (same compose file), TLS.
- Germany-wide data source behind the Provider interface.
- Redis for multi-instance cache.
