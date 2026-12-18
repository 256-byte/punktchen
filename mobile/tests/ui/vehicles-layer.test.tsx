import { afterEach, beforeEach, describe, expect, it, jest } from '@jest/globals';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react-native';
import type { ReactNode } from 'react';
import { AccessibilityInfo } from 'react-native';

import { createApiClient, type ApiClientOptions } from '@/api/client';
import type { NearbyResponse } from '@/api/nearby';
import type { Vehicle } from '@/layers/vehicles/VehicleMarker';
import { createLocationStore } from '@/state/location';
import { viewportStore } from '@/state/viewport';
import { MapScreen } from '@/ui/MapScreen';

import { regionMoves } from './maps-mock';

jest.mock(
  'react-native-maps',
  () => jest.requireActual<typeof import('./maps-mock')>('./maps-mock').mapsMock,
);

const BASE = 'http://192.168.178.29:8080';
const ALEX = { lat: 52.5215, lng: 13.4113 };
const NOW = Date.parse('2026-12-18T17:00:00+01:00');

/** Berlin time as the API writes it, s seconds from NOW. */
function at(s: number): string {
  return new Date(NOW + s * 1000 + 3_600_000).toISOString().replace(/\.\d{3}Z$/, '+01:00');
}

const stop = (id: string, lng: number, arrive: number, depart = arrive) => ({
  stopId: id,
  location: { lat: 52.52, lng },
  arrive: at(arrive),
  depart: at(depart),
});

const vehicle = (over: Partial<Vehicle> = {}): Vehicle => ({
  id: '2026-12-18/1',
  tripId: '1',
  serviceDate: '2026-12-18',
  line: 'M4',
  mode: 'tram',
  color: '#D82020',
  headsign: 'S Hackescher Markt',
  source: 'realtime',
  // Left stop a 30 s ago, at stop b in 30 s, then c.
  path: [stop('a', 13.4, -60, -30), stop('b', 13.41, 30, 50), stop('c', 13.42, 120)],
  ...over,
});

function nearby(vehicles: Vehicle[]): NearbyResponse {
  return {
    meta: {
      generatedAt: new Date(NOW).toISOString(),
      attribution: ['Data: VBB (CC BY 4.0)'],
      layers: { transit: { version: 1, status: 'ok' }, vehicles: { version: 1, status: 'ok' } },
    },
    layers: {
      transit: { layer: 'transit', features: [] },
      vehicles: { layer: 'vehicles', features: vehicles },
    },
  };
}

type FakeFetch = NonNullable<ApiClientOptions['fetch']>;
let requests: URL[];
let body: NearbyResponse;
const fakeFetch: FakeFetch = async (request) => {
  requests.push(new URL(request.url));
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
};

async function renderMap() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { gcTime: Infinity } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
  await render(
    <MapScreen
      position={ALEX}
      source="live"
      baseUrl={{ ok: true, url: BASE }}
      client={createApiClient(BASE, { fetch: fakeFetch })}
      store={createLocationStore()}
      devTools={false}
    />,
    { wrapper },
  );
}

beforeEach(() => {
  jest.useFakeTimers({ now: NOW, advanceTimers: true });
  // RN's AccessibilityInfo is a jest.fn: a spy's mockResolvedValue outlives
  // restoreAllMocks, so every test sets it.
  jest.spyOn(AccessibilityInfo, 'isReduceMotionEnabled').mockResolvedValue(false);
  requests = [];
  regionMoves.length = 0;
  body = nearby([
    vehicle(),
    vehicle({ id: '2026-12-18/2', tripId: '2', line: 'U5', mode: 'ubahn', source: 'scheduled' }),
    // Not there yet: reaches its path in 5 min.
    vehicle({
      id: '2026-12-18/3',
      tripId: '3',
      path: [stop('a', 13.4, 300), stop('b', 13.41, 400)],
    }),
  ]);
});

afterEach(() => {
  viewportStore.setState({ bounds: null });
  jest.useRealTimers();
  jest.restoreAllMocks();
});

describe('vehicles layer on the map (task 11.4)', () => {
  it('asks for vehicles with the other layers and draws those on their path', async () => {
    await renderMap();
    await waitFor(() => expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2));
    expect(requests[0]?.searchParams.get('layers')).toBe('transit,toilets,fountains,vehicles');
    expect(screen.getByTestId('vehicle-realtime')).toBeOnTheScreen();
    expect(screen.getByTestId('vehicle-scheduled')).toBeOnTheScreen();
    expect(screen.getByLabelText('Tram M4 to S Hackescher Markt, estimated position')).toBeTruthy();
    expect(
      screen.getByLabelText('U-Bahn U5 to S Hackescher Markt, estimated position, timetable only'),
    ).toBeTruthy();
  });

  it('moves the marker along its path with the clock', async () => {
    await renderMap();
    await waitFor(() => expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2));
    // First step: put there at once; between a (13.40) and b (13.41).
    const first = regionMoves.find((m) => m.kind === 'set');
    expect(first?.longitude).toBeGreaterThan(13.4);
    expect(first?.longitude).toBeLessThan(13.41);
    await act(async () => {
      jest.advanceTimersByTime(3000);
    });
    const glides = regionMoves.filter((m) => m.kind === 'timing');
    expect(glides.length).toBeGreaterThan(0);
    // Toward b, never backwards (both vehicles share the path: pairs of equal steps).
    const lngs = glides.map((m) => m.longitude);
    expect(lngs).toEqual([...lngs].sort((a, b) => a - b));
    expect(lngs[lngs.length - 1]).toBeGreaterThan(lngs[0]!);
    expect(Math.max(...lngs)).toBeLessThanOrEqual(13.41);
  });

  it('jumps instead of animating with Reduce Motion', async () => {
    jest.spyOn(AccessibilityInfo, 'isReduceMotionEnabled').mockResolvedValue(true);
    await renderMap();
    await waitFor(() => expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2));
    regionMoves.length = 0;
    await act(async () => {
      jest.advanceTimersByTime(3000);
    });
    expect(regionMoves.length).toBeGreaterThan(0);
    expect(regionMoves.every((m) => m.kind === 'set')).toBe(true);
  });

  it('animates only the vehicles on screen', async () => {
    await renderMap();
    await waitFor(() => expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2));
    // The map looks at Spandau: the vehicles near Alexanderplatz are put in
    // place each second, not animated.
    viewportStore
      .getState()
      .setRegion({ latitude: 52.535, longitude: 13.2, latitudeDelta: 0.02, longitudeDelta: 0.03 });
    regionMoves.length = 0;
    await act(async () => {
      jest.advanceTimersByTime(3000);
    });
    expect(regionMoves.length).toBeGreaterThan(0);
    expect(regionMoves.every((m) => m.kind === 'set')).toBe(true);
    // Back to Alexanderplatz: they glide again.
    viewportStore
      .getState()
      .setRegion({ latitude: 52.52, longitude: 13.405, latitudeDelta: 0.02, longitudeDelta: 0.03 });
    regionMoves.length = 0;
    await act(async () => {
      jest.advanceTimersByTime(2000);
    });
    expect(regionMoves.some((m) => m.kind === 'timing')).toBe(true);
  });

  it('switches the layer off and on without a new request', async () => {
    await renderMap();
    await waitFor(() => expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2));
    const toggle = screen.getByRole('switch', { name: 'Vehicles, estimated positions' });
    await fireEvent.press(toggle);
    expect(screen.queryAllByTestId('vehicle-marker')).toHaveLength(0);
    await fireEvent.press(toggle);
    expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2);
    expect(requests).toHaveLength(1);
  });

  it('opens a sheet with the line, direction and what the position is based on', async () => {
    await renderMap();
    await waitFor(() => expect(screen.getAllByTestId('vehicle-marker')).toHaveLength(2));
    await act(async () =>
      fireEvent.press(screen.getByLabelText(/^U-Bahn U5 to S Hackescher Markt/)),
    );
    const sheet = screen.getByTestId('bottom-sheet');
    expect(within(sheet).getByText('U5')).toBeOnTheScreen();
    expect(within(sheet).getByText('S Hackescher Markt')).toBeOnTheScreen();
    expect(within(sheet).getByTestId('vehicle-source')).toHaveTextContent(/^Timetable only/);
    expect(within(sheet).getByText(/not from GPS/)).toBeOnTheScreen();
    expect(within(sheet).getByText('Data: VBB (CC BY 4.0)')).toBeOnTheScreen();
  });
});
