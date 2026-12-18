// Estimated vehicle positions (ADR-0011, task 11.3): where a vehicle is on
// its timed path at a given time. The backend sends the path (stops with
// absolute arrive/depart times, DATA_MODEL §5.2 `layers.vehicles`); the
// device evaluates it every frame, so this stays cheap and allocation-light.
// Pure TypeScript: no React / React Native imports (CLAUDE.md rule 10).

import type { components } from '../api/schema.gen';

import type { LatLng } from './geo';
import { parseTimestamp, SECOND } from './time';

type ApiPathStop = components['schemas']['PathStop'];

/** One stop of a path with its times in epoch ms. */
export interface TimedStop {
  lat: number;
  lng: number;
  arrive: number;
  depart: number;
}

/**
 * The path in epoch ms, or null if it cannot be drawn: empty, a timestamp
 * that does not parse, a stop that departs before it arrives, or times that
 * run backwards from one stop to the next (the contract rules them out).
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
    out.push({ lat: stop.location.lat, lng: stop.location.lng, arrive, depart });
  }
  return out;
}

/**
 * Where the vehicle is at a time:
 * - `before`: it has not reached the path yet (not drawn);
 * - `at`: it stands at stop `index`;
 * - `moving`: between stop `index` and the next, `progress` 0..1 of the way;
 * - `after`: it reached the last stop and is gone or beyond the path.
 * `heading` is the compass direction in degrees (0 = north, clockwise) of
 * the leg it is on or about to take; null for a single-stop path.
 */
export type VehicleState =
  | { kind: 'before' }
  | { kind: 'after' }
  | (LatLng & { kind: 'at'; index: number; heading: number | null })
  | (LatLng & { kind: 'moving'; index: number; progress: number; heading: number });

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

/** Compass bearing from a to b in degrees [0, 360); flat earth at city scale. */
export function bearing(a: LatLng, b: LatLng): number {
  const dy = b.lat - a.lat;
  const dx = (b.lng - a.lng) * Math.cos(((a.lat + b.lat) / 2) * (Math.PI / 180));
  if (dx === 0 && dy === 0) {
    return 0;
  }
  const deg = (Math.atan2(dx, dy) * 180) / Math.PI;
  return deg < 0 ? deg + 360 : deg;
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
    const heading = next ? bearing(stop, next) : null;
    return { kind: 'at', index: i, lat: stop.lat, lng: stop.lng, heading };
  }
  const progress = travelled(
    (t - stop.depart) / (next.arrive - stop.depart),
    next.arrive - stop.depart,
    rampMs,
  );
  return {
    kind: 'moving',
    index: i,
    progress,
    lat: stop.lat + (next.lat - stop.lat) * progress,
    lng: stop.lng + (next.lng - stop.lng) * progress,
    heading: bearing(stop, next),
  };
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
 *   not run in the background), or Reduce Motion (positions every 5 s).
 * `lastStep`: the time of the previous step, null for the first.
 */
export type VehicleStep =
  { kind: 'hide' } | (LatLng & { kind: 'glide'; durationMs: number }) | (LatLng & { kind: 'jump' });

export function vehicleStep(
  path: readonly TimedStop[],
  now: number,
  lastStep: number | null,
  reduceMotion: boolean,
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
  return { kind: 'glide', lat: to.lat, lng: to.lng, durationMs: VEHICLE_STEP_MS };
}

/** Whether the vehicle is on the map at `now`. */
export function isOnMap(path: readonly TimedStop[], now: number): boolean {
  const k = positionAt(path, now).kind;
  return k === 'at' || k === 'moving';
}

/**
 * Its direction for the arrow, rounded to 15° so the marker re-renders
 * only when it turns visibly; null when it has none (single stop) or is not
 * on the map.
 */
export function vehicleHeading(path: readonly TimedStop[], now: number): number | null {
  const s = positionAt(path, now);
  if ((s.kind !== 'at' && s.kind !== 'moving') || s.heading === null) {
    return null;
  }
  return (Math.round(s.heading / 15) * 15) % 360;
}
