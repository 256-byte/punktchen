import { describe, expect, it } from 'vitest';

import {
  distanceMeters,
  inBounds,
  MAX_3D_ALTITUDE_M,
  MIN_3D_ZOOM,
  PITCH_3D_DEG,
  pitchCamera,
  regionAround,
  regionBounds,
} from './geo';

const wedding = { lat: 52.5427, lng: 13.366 };
const alexanderplatz = { lat: 52.521512, lng: 13.411267 };

describe('distanceMeters', () => {
  it('is 0 for the same point', () => {
    expect(distanceMeters(wedding, wedding)).toBe(0);
  });

  it('measures short distances (150 m is the refetch threshold)', () => {
    // 0.001° latitude ≈ 111.2 m everywhere.
    expect(distanceMeters(wedding, { lat: wedding.lat + 0.001, lng: wedding.lng })).toBeCloseTo(
      111.19,
      1,
    );
    // 0.001° longitude ≈ 111.2 m × cos(52.54°) ≈ 67.6 m in Berlin.
    expect(distanceMeters(wedding, { lat: wedding.lat, lng: wedding.lng + 0.001 })).toBeCloseTo(
      67.65,
      1,
    );
  });

  it('measures across the city and is symmetric', () => {
    // 2.36 km south, 3.06 km east.
    const d = distanceMeters(wedding, alexanderplatz);
    expect(d).toBeGreaterThan(3_850);
    expect(d).toBeLessThan(3_880);
    expect(distanceMeters(alexanderplatz, wedding)).toBeCloseTo(d, 6);
  });

  it('handles antipodes', () => {
    expect(distanceMeters({ lat: 0, lng: 0 }, { lat: 0, lng: 180 })).toBeCloseTo(
      Math.PI * 6_371_008.8,
      0,
    );
  });
});

describe('regionAround', () => {
  it('shows the radius with a margin, wider in degrees of longitude', () => {
    const r = regionAround(wedding, 500);
    expect(r.latitude).toBe(wedding.lat);
    expect(r.longitude).toBe(wedding.lng);
    // Edges of the region are 600 m from the centre in both directions.
    const north = { lat: wedding.lat + r.latitudeDelta / 2, lng: wedding.lng };
    const east = { lat: wedding.lat, lng: wedding.lng + r.longitudeDelta / 2 };
    expect(distanceMeters(wedding, north)).toBeCloseTo(600, 0);
    expect(distanceMeters(wedding, east)).toBeCloseTo(600, 0);
    expect(r.longitudeDelta).toBeGreaterThan(r.latitudeDelta);
  });
});

describe('pitchCamera (task 7.4)', () => {
  it('tilts to 3D with building-range altitude and zoom on iOS and Android', () => {
    // At default 500 m radius (latitudeDelta ≈ 0.0108), clamps altitude/zoom into 3D building range.
    expect(pitchCamera(true, 0.0108)).toEqual({
      pitch: PITCH_3D_DEG,
      heading: 0,
      altitude: MAX_3D_ALTITUDE_M,
      zoom: MIN_3D_ZOOM,
    });

    // When already zoomed in to street level (0.002° ≈ 222 m), preserves closer altitude/zoom.
    const street = pitchCamera(true, 0.002, wedding);
    expect(street.center).toEqual({ latitude: wedding.lat, longitude: wedding.lng });
    expect(street.pitch).toBe(PITCH_3D_DEG);
    expect(street.altitude).toBeLessThan(MAX_3D_ALTITUDE_M);
    expect(street.zoom).toBeGreaterThan(MIN_3D_ZOOM);
  });

  it('resets pitch and heading to 0 without forcing zoom when returning to 2D', () => {
    expect(pitchCamera(false, 0.0108)).toEqual({ pitch: 0, heading: 0 });
    expect(pitchCamera(false, 0.0108, wedding)).toEqual({
      center: { latitude: wedding.lat, longitude: wedding.lng },
      pitch: 0,
      heading: 0,
    });
  });
});

describe('regionBounds and inBounds', () => {
  const r = { latitude: 52.5, longitude: 13.4, latitudeDelta: 0.02, longitudeDelta: 0.04 };

  it('box the region, grown by a share of its span', () => {
    expect(regionBounds(r)).toEqual({ south: 52.49, west: 13.38, north: 52.51, east: 13.42 });
    const b = regionBounds(r, 0.25);
    expect(b.south).toBeCloseTo(52.485, 9);
    expect(b.east).toBeCloseTo(13.43, 9);
  });

  it('tell whether a point is inside, edges included', () => {
    const b = regionBounds(r);
    expect(inBounds(b, { lat: 52.5, lng: 13.4 })).toBe(true);
    expect(inBounds(b, { lat: 52.51, lng: 13.42 })).toBe(true);
    expect(inBounds(b, { lat: 52.52, lng: 13.4 })).toBe(false);
    expect(inBounds(b, { lat: 52.5, lng: 13.37 })).toBe(false);
  });
});
