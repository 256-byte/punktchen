import { type ComponentType, type ReactNode, useEffect, useMemo, useState } from 'react';
import { Text, View } from 'react-native';
import { AnimatedRegion, type MapMarkerProps, MarkerAnimated } from 'react-native-maps';

import type { components } from '@/api/schema.gen';
import { badgeColor, textColorOn } from '@/core/directions';
import {
  isOnMap,
  parsePath,
  positionAt,
  type TimedStop,
  vehicleHeading,
  vehicleStep,
} from '@/core/vehicles';
import { useReduceMotion } from '@/lib/reduceMotion';
import { type ClockStore, clockStore, useNow } from '@/state/clock';
import { themedStyles } from '@/ui/theme';

export type Vehicle = components['schemas']['Vehicle'];

/** Above toilets and fountains, below the departure bubbles (PLAN 11.4). */
export const VEHICLE_Z_INDEX = 2;

const SIZE = 26;
const ARROW = 6;

// Marker.Animated's types drop children and the AnimatedRegion coordinate
// its docs use.
const AnimatedMarker = MarkerAnimated as unknown as ComponentType<
  Omit<MapMarkerProps, 'coordinate'> & { coordinate: AnimatedRegion; children?: ReactNode }
>;

/**
 * One vehicle at its estimated position (ADR-0011): drawn only while it is
 * on its path, moved on every clock tick (task 11.3: AnimatedRegion).
 */
export function VehicleMarker({
  feature,
  onPress,
  clock = clockStore,
}: {
  feature: Vehicle;
  onPress: (feature: Vehicle) => void;
  clock?: ClockStore;
}) {
  const path = useMemo(() => parsePath(feature.path), [feature.path]);
  const shown = useNow((now) => path !== null && isOnMap(path, now), clock);
  if (!path || !shown) {
    return null;
  }
  return <MovingMarker feature={feature} path={path} onPress={onPress} clock={clock} />;
}

function MovingMarker({
  feature,
  path,
  onPress,
  clock,
}: {
  feature: Vehicle;
  path: TimedStop[];
  onPress: (feature: Vehicle) => void;
  clock: ClockStore;
}) {
  const reduceMotion = useReduceMotion();
  const [region] = useState(() => {
    const s = positionAt(path, clock.getState().now);
    const p = s.kind === 'at' || s.kind === 'moving' ? s : path[0]!;
    return new AnimatedRegion({
      latitude: p.lat,
      longitude: p.lng,
      latitudeDelta: 0,
      longitudeDelta: 0,
    });
  });
  const heading = useNow((now) => vehicleHeading(path, now), clock);

  // Moved on with the app clock: no timer of its own, and none in the
  // background (the clock does not tick there; the first tick back jumps).
  useEffect(() => {
    let last: number | null = null;
    const step = (now: number) => {
      const s = vehicleStep(path, now, last, reduceMotion);
      last = now;
      if (s.kind === 'hide') {
        return;
      }
      const to = { latitude: s.lat, longitude: s.lng, latitudeDelta: 0, longitudeDelta: 0 };
      region.stopAnimation(() => {});
      if (s.kind === 'jump') {
        region.setValue(to);
      } else {
        region
          .timing({
            ...to,
            duration: s.durationMs,
            easing: (x) => x,
            useNativeDriver: false,
            toValue: 0, // replaced per field by AnimatedRegion
          })
          .start();
      }
    };
    step(clock.getState().now);
    const unsubscribe = clock.subscribe((state, prev) => {
      if (state.now !== prev.now) step(state.now);
    });
    return () => {
      unsubscribe();
      region.stopAnimation(() => {});
    };
  }, [path, reduceMotion, region, clock]);

  return (
    <AnimatedMarker
      testID="vehicle-marker"
      coordinate={region}
      anchor={{ x: 0.5, y: 0.5 }}
      zIndex={VEHICLE_Z_INDEX}
      tracksViewChanges={false}
      onPress={() => onPress(feature)}
      accessibilityLabel={vehicleAccessibilityLabel(feature)}
    >
      <View
        accessible
        accessibilityRole="button"
        accessibilityLabel={vehicleAccessibilityLabel(feature)}
        accessibilityHint="Opens details"
      >
        <VehicleBadge vehicle={feature} heading={heading} />
      </View>
    </AnimatedMarker>
  );
}

/** "Tram M4 to S Hackescher Markt, estimated position" (+ timetable only). */
export function vehicleAccessibilityLabel(v: Vehicle): string {
  const timetable = v.source === 'scheduled' ? ', timetable only' : '';
  return `${MODE_NAMES[v.mode]} ${v.line} to ${v.headsign}, estimated position${timetable}`;
}

const MODE_NAMES: Record<Vehicle['mode'], string> = {
  regional: 'Train',
  sbahn: 'S-Bahn',
  ubahn: 'U-Bahn',
  tram: 'Tram',
  bus: 'Bus',
  ferry: 'Ferry',
  other: 'Vehicle',
};

/**
 * The line on its colour in a circle, an arrow on the rim toward where it
 * goes. Timetable-only vehicles are pale with a dashed rim (user decision
 * 2026-12-17).
 */
export function VehicleBadge({ vehicle, heading }: { vehicle: Vehicle; heading: number | null }) {
  const styles = useStyles();
  const background = badgeColor(vehicle);
  const scheduled = vehicle.source === 'scheduled';
  return (
    <View
      style={[styles.frame, scheduled && styles.scheduled]}
      testID={`vehicle-${vehicle.source}`}
    >
      {heading !== null ? (
        <View style={[styles.arrowRing, { transform: [{ rotate: `${heading}deg` }] }]}>
          <View style={[styles.arrow, { borderBottomColor: background }]} />
        </View>
      ) : null}
      <View style={[styles.dot, scheduled && styles.dotScheduled, { backgroundColor: background }]}>
        <Text style={[styles.line, { color: textColorOn(background) }]} numberOfLines={1}>
          {vehicle.line}
        </Text>
      </View>
    </View>
  );
}

const FRAME = SIZE + 2 * ARROW + 4;

const useStyles = themedStyles(({ colors, fontWeight }) => ({
  frame: {
    width: FRAME,
    height: FRAME,
    alignItems: 'center',
    justifyContent: 'center',
  },
  scheduled: {
    opacity: 0.55,
  },
  arrowRing: {
    position: 'absolute',
    width: FRAME,
    height: FRAME,
    alignItems: 'center',
  },
  arrow: {
    width: 0,
    height: 0,
    borderLeftWidth: ARROW,
    borderRightWidth: ARROW,
    borderBottomWidth: ARROW + 1,
    borderLeftColor: 'transparent',
    borderRightColor: 'transparent',
  },
  dot: {
    minWidth: SIZE,
    height: SIZE,
    paddingHorizontal: 3,
    borderRadius: SIZE / 2,
    borderWidth: 2,
    borderColor: colors.surface,
    alignItems: 'center',
    justifyContent: 'center',
  },
  dotScheduled: {
    borderStyle: 'dashed',
    borderColor: colors.text,
  },
  line: {
    fontSize: 10,
    fontWeight: fontWeight.bold,
  },
}));
