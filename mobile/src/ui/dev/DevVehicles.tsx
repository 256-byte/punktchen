import { type ComponentType, type ReactNode, useEffect, useMemo, useState } from 'react';
import { Animated as RNAnimated, Text, View } from 'react-native';
import { AnimatedRegion, Marker, MarkerAnimated, type MapMarkerProps } from 'react-native-maps';
import Reanimated, {
  useAnimatedProps,
  useFrameCallback,
  useSharedValue,
} from 'react-native-reanimated';

import type { ApiClient } from '@/api/client';
import type { components } from '@/api/schema.gen';
import type { LatLng } from '@/core/geo';
import { parsePath, positionAt, type TimedStop } from '@/core/vehicles';

import { themedStyles } from '../theme';
import type { VehicleTechnique } from './look';

type ApiVehicle = components['schemas']['Vehicle'];

interface SpikeVehicle {
  id: string;
  line: string;
  color: string;
  dimmed: boolean;
  path: TimedStop[];
}

/** A vehicle on the map, with where it was when it appeared. */
type ShownVehicle = SpikeVehicle & { start: LatLng };

const REFRESH_MS = 15_000;
/** AnimatedRegion: one timing animation per vehicle to where it is 1 s later. */
const ANIMATED_STEP_MS = 1000;

/**
 * Task 11.3 renderer spike (development builds only): the vehicles around
 * the map centre, drawn by one of the techniques so the frame rates can be
 * compared on the phone (DevFpsMeter). Not the final layer (11.4).
 */
export default function DevVehicleMarkers({
  client,
  center,
  technique,
}: {
  client: ApiClient;
  center: LatLng;
  technique: Exclude<VehicleTechnique, 'off'>;
}) {
  const vehicles = useSpikeVehicles(client, center);
  // Which vehicles are on the map: once a second is enough for all techniques.
  const now = useNow(1000);
  const shown = useMemo(
    () =>
      vehicles.flatMap((v) => {
        const s = positionAt(v.path, now);
        return s.kind === 'at' || s.kind === 'moving'
          ? [{ ...v, start: { lat: s.lat, lng: s.lng } }]
          : [];
      }),
    [vehicles, now],
  );
  useEffect(() => {
    console.log(`[vehicles] ${technique}: ${shown.length} of ${vehicles.length} on the map`);
  }, [technique, shown.length, vehicles.length]);

  switch (technique) {
    case 'tick1':
    case 'tick5':
      return <TickMarkers vehicles={shown} hz={technique === 'tick1' ? 1 : 5} />;
    case 'animated':
      return shown.map((v) => <AnimatedRegionMarker key={v.id} vehicle={v} />);
    case 'reanimated':
      return shown.map((v) => <ReanimatedMarker key={v.id} vehicle={v} />);
  }
}

/** React state at hz: every marker gets a new coordinate prop on each tick. */
function TickMarkers({ vehicles, hz }: { vehicles: ShownVehicle[]; hz: number }) {
  const now = useNow(1000 / hz);
  return vehicles.map((v) => {
    const s = positionAt(v.path, now);
    if (s.kind === 'before' || s.kind === 'after') {
      return null;
    }
    return (
      <Marker
        key={v.id}
        coordinate={{ latitude: s.lat, longitude: s.lng }}
        anchor={{ x: 0.5, y: 0.5 }}
        tracksViewChanges={false}
      >
        <Dot vehicle={v} />
      </Marker>
    );
  });
}

// Marker.Animated's types drop children and the AnimatedRegion coordinate
// its docs use.
const RegionMarker = MarkerAnimated as unknown as ComponentType<
  Omit<MapMarkerProps, 'coordinate'> & { coordinate: AnimatedRegion; children?: ReactNode }
>;

/** react-native-maps' AnimatedRegion (RN Animated, JS driven). */
function AnimatedRegionMarker({ vehicle }: { vehicle: ShownVehicle }) {
  const [region] = useState(
    () =>
      new AnimatedRegion({
        latitude: vehicle.start.lat,
        longitude: vehicle.start.lng,
        latitudeDelta: 0,
        longitudeDelta: 0,
      }),
  );
  useEffect(() => {
    let animation: RNAnimated.CompositeAnimation | null = null;
    const step = () => {
      const s = positionAt(vehicle.path, Date.now() + ANIMATED_STEP_MS);
      if (s.kind !== 'at' && s.kind !== 'moving') {
        return;
      }
      animation = region.timing({
        latitude: s.lat,
        longitude: s.lng,
        latitudeDelta: 0,
        longitudeDelta: 0,
        duration: ANIMATED_STEP_MS,
        easing: (x) => x,
        useNativeDriver: false,
        toValue: 0, // replaced per field by AnimatedRegion
      });
      animation.start();
    };
    step();
    const id = setInterval(step, ANIMATED_STEP_MS);
    return () => {
      clearInterval(id);
      animation?.stop();
    };
  }, [region, vehicle.path]);
  return (
    <RegionMarker coordinate={region} anchor={{ x: 0.5, y: 0.5 }} tracksViewChanges={false}>
      <Dot vehicle={vehicle} />
    </RegionMarker>
  );
}

const ReanimatedMapMarker = Reanimated.createAnimatedComponent(Marker);

/** Position computed on the UI thread every frame (core positionAt as a worklet). */
function ReanimatedMarker({ vehicle }: { vehicle: ShownVehicle }) {
  const path = useSharedValue(vehicle.path);
  useEffect(() => {
    path.value = vehicle.path;
  }, [path, vehicle.path]);
  const first = vehicle.start;
  const lat = useSharedValue(first.lat);
  const lng = useSharedValue(first.lng);
  useFrameCallback(() => {
    const s = positionAt(path.value, Date.now());
    if (s.kind === 'at' || s.kind === 'moving') {
      lat.value = s.lat;
      lng.value = s.lng;
    }
  });
  const animatedProps = useAnimatedProps(() => ({
    coordinate: { latitude: lat.value, longitude: lng.value },
  }));
  return (
    <ReanimatedMapMarker
      coordinate={{ latitude: first.lat, longitude: first.lng }}
      animatedProps={animatedProps}
      anchor={{ x: 0.5, y: 0.5 }}
      tracksViewChanges={false}
    >
      <Dot vehicle={vehicle} />
    </ReanimatedMapMarker>
  );
}

function Dot({ vehicle }: { vehicle: SpikeVehicle }) {
  const styles = useStyles();
  return (
    <View
      style={[styles.dot, { backgroundColor: vehicle.color, opacity: vehicle.dimmed ? 0.5 : 1 }]}
    >
      <Text style={styles.label} numberOfLines={1}>
        {vehicle.line}
      </Text>
    </View>
  );
}

function useNow(everyMs: number): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), everyMs);
    return () => clearInterval(id);
  }, [everyMs]);
  return now;
}

/** /v1/nearby?layers=vehicles every 15 s, separate from the app's own request. */
function useSpikeVehicles(client: ApiClient, center: LatLng): SpikeVehicle[] {
  const [vehicles, setVehicles] = useState<SpikeVehicle[]>([]);
  const { lat, lng } = center;
  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      const { data } = await client.GET('/v1/nearby', {
        params: { query: { lat, lng, layers: ['vehicles'] } },
      });
      if (!cancelled && data) {
        setVehicles(toSpike(data.layers.vehicles?.features ?? []));
      }
    };
    void load();
    const id = setInterval(() => void load(), REFRESH_MS);
    return () => {
      cancelled = true;
      clearInterval(id);
    };
  }, [client, lat, lng]);
  return vehicles;
}

function toSpike(features: ApiVehicle[]): SpikeVehicle[] {
  return features.flatMap((f) => {
    const path = parsePath(f.path);
    return path
      ? [
          {
            id: f.id,
            line: f.line,
            color: f.color ?? '#555555',
            dimmed: f.source === 'scheduled',
            path,
          },
        ]
      : [];
  });
}

const useStyles = themedStyles(({ fontSize, fontWeight }) => ({
  dot: {
    minWidth: 22,
    height: 22,
    paddingHorizontal: 4,
    borderRadius: 11,
    borderWidth: 2,
    borderColor: '#ffffff',
    alignItems: 'center',
    justifyContent: 'center',
  },
  label: {
    color: '#ffffff',
    fontSize: fontSize.caption,
    fontWeight: fontWeight.bold,
  },
}));
