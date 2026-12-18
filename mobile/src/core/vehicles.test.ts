import { describe, expect, it } from 'vitest';

import { MINUTE, SECOND } from './time';
import {
  decodePolyline,
  isOnMap,
  parsePath,
  pointAlong,
  positionAt,
  type TimedStop,
  travelled,
  wayOf,
  VEHICLE_STEP_MS,
  vehicleStep,
} from './vehicles';

const T0 = Date.parse('2026-12-17T23:20:00+01:00');
const at = (s: number) => T0 + s * SECOND;

// Three stops due east, then north: 0 → 60 s at A, 60–120 s to B, 120–150 s
// at B, 150–270 s to C.
const A = { lat: 52.52, lng: 13.4 };
const B = { lat: 52.52, lng: 13.41 };
const C = { lat: 52.53, lng: 13.41 };
const path: TimedStop[] = [
  { ...A, arrive: at(0), depart: at(60) },
  { ...B, arrive: at(120), depart: at(150) },
  { ...C, arrive: at(270), depart: at(270) },
];

function stamp(ms: number): string {
  // Berlin winter offset, as the API sends it.
  const d = new Date(ms + 60 * MINUTE);
  return d.toISOString().replace(/\.\d{3}Z$/, '+01:00');
}

function apiStop(s: TimedStop) {
  return {
    stopId: 'x',
    location: { lat: s.lat, lng: s.lng },
    arrive: stamp(s.arrive),
    depart: stamp(s.depart),
  };
}

describe('parsePath', () => {
  it('turns API stops into epoch ms', () => {
    expect(parsePath(path.map(apiStop))).toEqual(path);
  });

  it('rejects what cannot be drawn', () => {
    const ok = path.map(apiStop);
    expect(parsePath([])).toBeNull();
    expect(parsePath([{ ...ok[0]!, arrive: '23:20' }])).toBeNull();
    expect(parsePath([{ ...ok[0]!, depart: 'x' }])).toBeNull();
    expect(parsePath([{ ...ok[1]!, depart: ok[0]!.arrive }])).toBeNull(); // departs before arriving
    expect(parsePath([ok[1]!, ok[0]!])).toBeNull(); // backwards
  });
});

describe('positionAt', () => {
  const linear = { rampMs: 0 };

  it('is not there before the first arrive and gone at the last arrive', () => {
    expect(positionAt(path, at(-1))).toEqual({ kind: 'before' });
    expect(positionAt(path, at(270))).toEqual({ kind: 'after' });
    expect(positionAt(path, at(999))).toEqual({ kind: 'after' });
    expect(positionAt([], at(0))).toEqual({ kind: 'before' });
  });

  it('stands at a stop from arrive to depart', () => {
    expect(positionAt(path, at(0))).toEqual({ kind: 'at', index: 0, ...A });
    expect(positionAt(path, at(59))).toMatchObject({ kind: 'at', index: 0 });
    expect(positionAt(path, at(120))).toEqual({ kind: 'at', index: 1, ...B });
  });

  it('moves between stops', () => {
    expect(positionAt(path, at(60), linear)).toMatchObject({
      kind: 'moving',
      index: 0,
      progress: 0,
      ...A,
    });
    const half = positionAt(path, at(90), linear);
    expect(half).toMatchObject({ kind: 'moving', index: 0, progress: 0.5 });
    if (half.kind !== 'moving') throw new Error(half.kind);
    expect(half.lat).toBeCloseTo(52.52);
    expect(half.lng).toBeCloseTo(13.405);
    const toC = positionAt(path, at(180), linear);
    expect(toC).toMatchObject({ kind: 'moving', index: 1, progress: 0.25 });
  });

  it('speeds up and slows down near stops by default', () => {
    const early = positionAt(path, at(65));
    const late = positionAt(path, at(115));
    if (early.kind !== 'moving' || late.kind !== 'moving') throw new Error('not moving');
    expect(early.progress).toBeLessThan(5 / 60);
    expect(late.progress).toBeGreaterThan(55 / 60);
    expect(positionAt(path, at(90))).toMatchObject({ progress: 0.5 });
  });

  it('a single-stop path waits there until it departs', () => {
    const one = [{ ...A, arrive: at(0), depart: at(30) }];
    expect(positionAt(one, at(10))).toEqual({ kind: 'at', index: 0, ...A });
    expect(positionAt(one, at(30))).toEqual({ kind: 'after' });
  });

  it('jumps over a stop with no dwell and a zero-time leg', () => {
    const p: TimedStop[] = [
      { ...A, arrive: at(0), depart: at(0) },
      { ...B, arrive: at(0), depart: at(0) },
      { ...C, arrive: at(60), depart: at(60) },
    ];
    expect(positionAt(p, at(0))).toMatchObject({ kind: 'moving', index: 1, progress: 0 });
    expect(positionAt(p, at(30), linear)).toMatchObject({
      kind: 'moving',
      index: 1,
      progress: 0.5,
    });
  });

  it('is gone on reaching the last stop, even if that stop has a dwell', () => {
    const p: TimedStop[] = [
      { ...A, arrive: at(0), depart: at(10) },
      { ...B, arrive: at(20), depart: at(40) },
    ];
    expect(positionAt(p, at(19))).toMatchObject({ kind: 'moving', index: 0 });
    expect(positionAt(p, at(20))).toEqual({ kind: 'after' });
  });
});

describe('travelled', () => {
  it('starts at 0, ends at 1, never runs backwards', () => {
    for (const ramp of [0, 15_000, 1e9]) {
      let prev = -1;
      for (let u = 0; u <= 1.0001; u += 0.01) {
        const s = travelled(u, 60_000, ramp);
        expect(s).toBeGreaterThanOrEqual(prev - 1e-12);
        prev = s;
      }
      expect(travelled(0, 60_000, ramp)).toBe(0);
      expect(travelled(1, 60_000, ramp)).toBeCloseTo(1);
    }
  });

  it('is linear without a ramp or for a zero-length leg, and clamps', () => {
    expect(travelled(0.3, 60_000, 0)).toBe(0.3);
    expect(travelled(0.3, 0, 15_000)).toBe(0.3);
    expect(travelled(-1, 60_000, 15_000)).toBe(0);
    expect(travelled(2, 60_000, 15_000)).toBeCloseTo(1);
  });

  it('ramps at most a quarter of the leg on each end', () => {
    // 60 s leg, 15 s ramp → r = 0.25: a quarter of the time covers 1/6 of the way.
    expect(travelled(0.25, 60_000, 15_000)).toBeCloseTo(1 / 6);
    expect(travelled(0.25, 60_000, 1e9)).toBeCloseTo(1 / 6);
    expect(travelled(0.5, 60_000, 15_000)).toBeCloseTo(0.5);
  });
});

// Google's example: (38.5, -120.2), (40.7, -120.95), (43.252, -126.453).
const GOOGLE = '_p~iF~ps|U_ulLnnqC_mqNvxq`@';

describe('decodePolyline', () => {
  it('reads the encoded format', () => {
    const pts = decodePolyline(GOOGLE)!;
    expect(pts).toHaveLength(3);
    expect(pts[0]).toEqual({ lat: 38.5, lng: -120.2 });
    expect(pts[2]!.lat).toBeCloseTo(43.252, 5);
    expect(pts[2]!.lng).toBeCloseTo(-126.453, 5);
    expect(decodePolyline('')).toEqual([]);
  });

  it('rejects what is not one', () => {
    expect(decodePolyline('_p~iF')).toBeNull(); // latitude without longitude
    expect(decodePolyline('_p~')).toBeNull(); // value cut off
    expect(decodePolyline(' ')).toBeNull(); // below the alphabet
  });
});

// An L-shaped way from A: 500 m east, then 500 m north.
const corner = { lat: 52.52, lng: 13.4 + 500 / (111_320 * Math.cos((52.52 * Math.PI) / 180)) };
const north = { lat: 52.52 + 500 / 111_320, lng: corner.lng };

describe('wayOf and pointAlong', () => {
  it('measure the way and find points along it', () => {
    expect(wayOf(null)).toBeNull();
    expect(wayOf([A])).toBeNull();
    const way = wayOf([A, corner, north])!;
    expect(way.meters[2]).toBeCloseTo(1000, 0);
    const mid = pointAlong(way, 0.5);
    expect(mid.lat).toBeCloseTo(corner.lat, 6);
    expect(mid.lng).toBeCloseTo(corner.lng, 6);
    expect(pointAlong(way, 0.75).lat).toBeCloseTo(52.52 + 250 / 111_320, 6);
    expect(pointAlong(way, 2)).toEqual(north);
    expect(pointAlong(way, -1)).toEqual(A);
    // A zero-length piece does not divide by zero.
    expect(pointAlong(wayOf([A, A, corner])!, 0)).toEqual(A);
  });
});

describe('moving along a way (task 11.5)', () => {
  const p: TimedStop[] = [
    { ...A, arrive: at(0), depart: at(0), way: wayOf([A, corner, north])! },
    { ...north, arrive: at(100), depart: at(100) },
  ];

  it('follows the way, not the straight line', () => {
    const s = positionAt(p, at(50), { rampMs: 0 });
    if (s.kind !== 'moving') throw new Error(s.kind);
    expect(s.lat).toBeCloseTo(corner.lat, 6);
    expect(s.lng).toBeCloseTo(corner.lng, 6);
  });

  it('parsePath keeps a line that decodes and drops one that does not', () => {
    const api = [
      { ...apiStop(path[0]!), line: GOOGLE },
      { ...apiStop(path[1]!), line: '_p~' },
      apiStop(path[2]!),
    ];
    const parsed = parsePath(api)!;
    expect(parsed[0]!.way?.points).toHaveLength(3);
    expect(parsed[1]!.way).toBeUndefined();
    expect(parsed[2]!.way).toBeUndefined();
  });
});

describe('vehicleStep', () => {
  it('hides a vehicle that is not on the path now', () => {
    expect(vehicleStep(path, at(-5), null, false)).toEqual({ kind: 'hide' });
    expect(vehicleStep(path, at(300), at(299), false)).toEqual({ kind: 'hide' });
  });

  it('jumps on the first step and after a long gap, glides one step ahead otherwise', () => {
    expect(vehicleStep(path, at(30), null, false)).toEqual({ kind: 'jump', ...A });
    expect(vehicleStep(path, at(90), at(80), false)).toMatchObject({ kind: 'jump' });
    expect(vehicleStep(path, at(90), at(91), false)).toMatchObject({ kind: 'jump' }); // clock went back
    const glide = vehicleStep(path, at(90), at(89), false);
    const ahead = positionAt(path, at(91));
    expect(glide).toMatchObject({ kind: 'glide', durationMs: VEHICLE_STEP_MS });
    if (glide.kind !== 'glide' || ahead.kind !== 'moving') throw new Error('kinds');
    expect(glide.lng).toBeCloseTo(ahead.lng, 9);
  });

  it('jumps without animating while off screen, glides when it is or comes on screen', () => {
    const off = () => false;
    expect(vehicleStep(path, at(90), at(89), false, off)).toMatchObject({ kind: 'jump' });
    expect(vehicleStep(path, at(90), at(89), false, () => true)).toMatchObject({ kind: 'glide' });
    // Only where it goes is on screen: it glides into view.
    const here = positionAt(path, at(90));
    if (here.kind !== 'moving') throw new Error(here.kind);
    const entering = (p: { lng: number }) => p.lng > here.lng;
    expect(vehicleStep(path, at(90), at(89), false, entering)).toMatchObject({ kind: 'glide' });
  });

  it('glides into the last stop instead of stopping short of it', () => {
    expect(vehicleStep(path, at(269.5), at(268.5), false)).toMatchObject({ kind: 'glide', ...C });
  });

  it('with Reduce Motion jumps to where it was at the last 5 s mark', () => {
    const s = vehicleStep(path, at(93), at(92), true);
    const mark = positionAt(path, at(90));
    if (s.kind !== 'jump' || mark.kind !== 'moving') throw new Error('kinds');
    expect(s.lng).toBe(mark.lng);
    // The 5 s mark before the path: it shows where it is now.
    const p: TimedStop[] = [
      { ...A, arrive: at(2), depart: at(10) },
      { ...B, arrive: at(20), depart: at(20) },
    ];
    expect(vehicleStep(p, at(3), null, true)).toEqual({ kind: 'jump', ...A });
  });
});

describe('isOnMap', () => {
  it('follow the position', () => {
    expect(isOnMap(path, at(-1))).toBe(false);
    expect(isOnMap(path, at(10))).toBe(true);
  });
});
