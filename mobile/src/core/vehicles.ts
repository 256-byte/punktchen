// Estimated vehicle positions (ADR-0011, tasks 11.3–11.5): where a vehicle
// is on its timed path at a given time. The backend sends the path (stops
// with absolute arrive/depart times and the way to the next stop,
// DATA_MODEL §5.2 `layers.vehicles`); the device evaluates it on every clock
// tick, so this stays cheap.
// Pure TypeScript: no React / React Native imports (CLAUDE.md rule 10).

import type { components } from '../api/schema.gen';

import type { LatLng } from './geo';
import { parseTimestamp, SECOND } from './time';

type ApiPathStop = components['schemas']['PathStop'];

/** A line with the distance of each point from its start (metres). */
export interface Way {
  points: LatLng[];
  meters: number[];
}

/** One stop of a path with its times in epoch ms and the way to the next stop. */
export interface TimedStop {
  lat: number;
  lng: number;
  arrive: number;
  depart: number;
  /** Along the route (task 11.5); missing: a straight line. */
  way?: Way;
}

/**
 * The path in epoch ms, or null if it cannot be drawn: empty, a timestamp
 * that does not parse, a stop that departs before it arrives, or times that
 * run backwards from one stop to the next (the contract rules them out).
 * A `line` that does not decode is dropped: that leg goes straight.
 */
export function parsePath(path: readonly ApiPathStop[]): TimedStop[] | null {
  if (path.length === 0) {
    return null;
  }
  const out: TimedStop[] = [];
  for (const stop of path) {
    const arrive = parseTimestamp(stop.arrive);
    const depart = parseTimestamp(stop.depart);
    if (arrive === null || depart === null || depart < arrive) {
      return null;
    }
    const prev = out[out.length - 1];
    if (prev && arrive < prev.depart) {
      return null;
    }
    const way = stop.line === undefined ? null : wayOf(decodePolyline(stop.line));
    out.push({
      lat: stop.location.lat,
      lng: stop.location.lng,
      arrive,
      depart,
      ...(way ? { way } : {}),
    });
  }
  return out;
}

/**
 * Google's encoded polyline format, precision 5 (the API's `line`); null if
 * the string is not one.
 */
export function decodePolyline(s: string): LatLng[] | null {
  const out: LatLng[] = [];
  let i = 0;
  let lat = 0;
  let lng = 0;
  while (i < s.length) {
    const d: number[] = [];
    for (let k = 0; k < 2; k += 1) {
      let result = 0;
      let factor = 1;
      for (;;) {
        if (i >= s.length) {
          return null;
        }
        const b = s.charCodeAt(i) - 63;
        i += 1;
        if (b < 0 || b > 63) {
          return null;
        }
        result += (b & 0x1f) * factor; // no bit shifts: values can pass 2^31
        factor *= 32;
        if (b < 0x20) {
          break;
        }
      }
      d.push(result % 2 === 1 ? -(result + 1) / 2 : result / 2);
    }
    lat += d[0]!;
    lng += d[1]!;
    out.push({ lat: lat / 1e5, lng: lng / 1e5 });
  }
  return out;
}

/** The way through the points, null for fewer than two. */
export function wayOf(points: LatLng[] | null): Way | null {
  if (!points || points.length < 2) {
    return null;
  }
  const meters = [0];
  for (let i = 1; i < points.length; i += 1) {
    meters.push(meters[i - 1]! + flatMeters(points[i - 1]!, points[i]!));
  }
  return { points, meters };
}

/** The point at share 0..1 of the way's length. */
export function pointAlong(way: Way, share: number): LatLng {
  const total = way.meters[way.meters.length - 1]!;
  const target = Math.min(1, Math.max(0, share)) * total;
  let i = 1;
  while (i < way.meters.length - 1 && way.meters[i]! < target) {
    i += 1;
  }
  const a = way.points[i - 1]!;
  const b = way.points[i]!;
  const len = way.meters[i]! - way.meters[i - 1]!;
  const f = len > 0 ? (target - way.meters[i - 1]!) / len : 1;
  return { lat: a.lat + (b.lat - a.lat) * f, lng: a.lng + (b.lng - a.lng) * f };
}

const METERS_PER_DEGREE = 111_320;

/** Distance in metres on a flat earth: exact enough between nearby points. */
function flatMeters(a: LatLng, b: LatLng): number {
  const k = Math.cos(((a.lat + b.lat) / 2) * (Math.PI / 180));
  return Math.hypot((b.lat - a.lat) * METERS_PER_DEGREE, (b.lng - a.lng) * METERS_PER_DEGREE * k);
}

/**
 * Where the vehicle is at a time:
 * - `before`: it has not reached the path yet (not drawn);
 * - `at`: it stands at stop `index`;
 * - `moving`: between stop `index` and the next, `progress` 0..1 of the way
 *   (along the stop's `way` if it has one, else straight);
 * - `after`: it reached the last stop and is gone or beyond the path.
 */
export type VehicleState =
  | { kind: 'before' }
  | { kind: 'after' }
  | (LatLng & { kind: 'at'; index: number })
  | (LatLng & { kind: 'moving'; index: number; progress: number });

/** How long a vehicle speeds up after a stop and slows down before one. */
export const DEFAULT_RAMP_MS = 15 * SECOND;

export interface PositionOptions {
  /** Speed-up and slow-down time at each end of a leg; 0 = constant speed. */
  rampMs?: number;
}

/**
 * Share of the leg covered after share u of its time, with a trapezoid speed
 * profile: constant acceleration for rampMs (at most a quarter of the leg),
 * constant speed, the same deceleration. Same start and end as linear, so
 * the arrival times stay exactly the backend's.
 */
export function travelled(u: number, legMs: number, rampMs: number): number {
  const x = Math.min(1, Math.max(0, u));
  const r = legMs > 0 ? Math.min(rampMs / legMs, 0.25) : 0;
  if (r === 0) {
    return x;
  }
  const v = 1 / (1 - r); // peak speed, in legs per leg time
  if (x < r) {
    return (v * x * x) / (2 * r);
  }
  if (x > 1 - r) {
    return 1 - (v * (1 - x) * (1 - x)) / (2 * r);
  }
  return v * (r / 2 + (x - r));
}

/** The state of a vehicle on a parsed path at time t (epoch ms). */
export function positionAt(
  path: readonly TimedStop[],
  t: number,
  { rampMs = DEFAULT_RAMP_MS }: PositionOptions = {},
): VehicleState {
  const first = path[0];
  const last = path[path.length - 1];
  if (!first || !last || t < first.arrive) {
    return { kind: 'before' };
  }
  // The contract: after the last arrive the vehicle is gone, except a
  // single-stop path, which is the stop the vehicle waits at.
  if (path.length > 1 ? t >= last.arrive : t >= last.depart) {
    return { kind: 'after' };
  }
  // Paths have about ten stops: a linear scan is cheaper than a search.
  let i = 0;
  while (i + 1 < path.length && t >= path[i + 1]!.arrive) {
    i += 1;
  }
  const stop = path[i]!;
  const next = path[i + 1];
  // Without a next stop it is a single-stop path (the last stop of a longer
  // one ended it above).
  if (t < stop.depart || !next) {
    return { kind: 'at', index: i, lat: stop.lat, lng: stop.lng };
  }
  const progress = travelled(
    (t - stop.depart) / (next.arrive - stop.depart),
    next.arrive - stop.depart,
    rampMs,
  );
  const here = stop.way
    ? pointAlong(stop.way, progress)
    : {
        lat: stop.lat + (next.lat - stop.lat) * progress,
        lng: stop.lng + (next.lng - stop.lng) * progress,
      };
  return { kind: 'moving', index: i, progress, ...here };
}

/** How often the marker is moved on (the app's clock tick, task 11.4). */
export const VEHICLE_STEP_MS = SECOND;

/** A longer gap than this between steps (app in the background) jumps instead of gliding. */
export const MAX_GLIDE_GAP_MS = 2.5 * SECOND;

/** With Reduce Motion the marker moves in jumps this far apart, without animation. */
export const REDUCED_MOTION_STEP_MS = 5 * SECOND;

/**
 * What a marker does on a clock step at `now` (the renderer chosen in task
 * 11.3: one timing animation per vehicle):
 * - `hide`: not on the map now;
 * - `glide`: animate from where it is to `lat`/`lng` over `durationMs`
 *   (where it will be one step later, so the motion has no pauses);
 * - `jump`: put it there at once: first step, after a long gap (timers do
 *   not run in the background), Reduce Motion (positions every 5 s), or
 *   off screen: neither where it is nor where it goes is `onScreen`
 *   (an animation nobody sees costs the JS thread ~60 frames a second;
 *   a jump costs one update).
 * `lastStep`: the time of the previous step, null for the first.
 * `onScreen`: missing = every place is on screen.
 */
export type VehicleStep =
  { kind: 'hide' } | (LatLng & { kind: 'glide'; durationMs: number }) | (LatLng & { kind: 'jump' });

export function vehicleStep(
  path: readonly TimedStop[],
  now: number,
  lastStep: number | null,
  reduceMotion: boolean,
  onScreen?: (p: LatLng) => boolean,
): VehicleStep {
  const here = positionAt(path, now);
  if (here.kind === 'before' || here.kind === 'after') {
    return { kind: 'hide' };
  }
  if (reduceMotion) {
    const shown = positionAt(path, now - (now % REDUCED_MOTION_STEP_MS));
    const p = shown.kind === 'at' || shown.kind === 'moving' ? shown : here;
    return { kind: 'jump', lat: p.lat, lng: p.lng };
  }
  if (lastStep === null || now - lastStep > MAX_GLIDE_GAP_MS || now < lastStep) {
    return { kind: 'jump', lat: here.lat, lng: here.lng };
  }
  const ahead = positionAt(path, now + VEHICLE_STEP_MS);
  const to = ahead.kind === 'at' || ahead.kind === 'moving' ? ahead : path[path.length - 1]!;
  if (onScreen && !onScreen(here) && !onScreen(to)) {
    return { kind: 'jump', lat: here.lat, lng: here.lng };
  }
  return { kind: 'glide', lat: to.lat, lng: to.lng, durationMs: VEHICLE_STEP_MS };
}

/** Whether the vehicle is on the map at `now`. */
export function isOnMap(path: readonly TimedStop[], now: number): boolean {
  const k = positionAt(path, now).kind;
  return k === 'at' || k === 'moving';
}
