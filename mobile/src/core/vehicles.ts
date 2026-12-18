// Estimated vehicle positions (ADR-0011, task 11.3): where a vehicle is on
// its timed path at a given time. The backend sends the path (stops with
// absolute arrive/depart times, DATA_MODEL §5.2 `layers.vehicles`); the
// device evaluates it every frame, so this stays cheap and allocation-light.
// Pure TypeScript: no React / React Native imports (CLAUDE.md rule 10).
// The 'worklet' directives let Reanimated run positionAt on the UI thread;
// elsewhere they are plain strings.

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

// The worklet helpers come before positionAt: the worklets Babel plugin
// turns these function declarations into constants (no hoisting), and a
// worklet captures what it calls when it is defined.

/**
 * Share of the leg covered after share u of its time, with a trapezoid speed
 * profile: constant acceleration for rampMs (at most a quarter of the leg),
 * constant speed, the same deceleration. Same start and end as linear, so
 * the arrival times stay exactly the backend's.
 */
export function travelled(u: number, legMs: number, rampMs: number): number {
  'worklet';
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
  'worklet';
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
  'worklet';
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
