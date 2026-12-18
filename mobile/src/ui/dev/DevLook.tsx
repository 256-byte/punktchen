import { lazy, Suspense, useState } from 'react';
import { Pressable, Text, View } from 'react-native';
import type { MapType } from 'react-native-maps';

import { hapticSelection } from '@/lib/haptics';

import { themedStyles } from '../theme';
import { MAP_TYPES, VEHICLE_TECHNIQUES, type VehicleTechnique } from './look';

// Loaded only when used: Jest and the normal map never load the meter's
// Reanimated frame callback.
const DevFpsMeter = lazy(() => import('./DevFpsMeter'));

/**
 * Task 10.0 (development builds only): switch the map type on the phone and
 * read the frame rate. Not the final UI (10.1).
 */
export function DevLookPanel({
  mapType,
  onChange,
  vehicles,
  onVehicles,
}: {
  mapType: MapType;
  onChange: (mapType: MapType) => void;
  /** Task 11.3 vehicle renderer spike. */
  vehicles: VehicleTechnique;
  onVehicles: (technique: VehicleTechnique) => void;
}) {
  const [open, setOpen] = useState(false);
  const styles = useStyles();
  const measuring = open || mapType !== 'standard' || vehicles !== 'off';
  const label = vehicles === 'off' ? mapType : `${mapType} ${vehicles}`;

  return (
    <View style={styles.container}>
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen((o) => !o)}
        style={({ pressed }) => [styles.toggle, pressed && styles.pressed]}
      >
        <Text style={styles.toggleLabel}>Dev: look</Text>
        {measuring ? (
          <Suspense fallback={null}>
            <DevFpsMeter label={label} style={styles.fps} />
          </Suspense>
        ) : null}
      </Pressable>
      {open ? (
        <View style={styles.panel}>
          <Text style={styles.rowLabel}>Map</Text>
          <View style={styles.chips}>
            {MAP_TYPES.map((m) => (
              <Chip
                key={m.value}
                label={m.label}
                on={mapType === m.value}
                onPress={() => {
                  hapticSelection();
                  onChange(m.value);
                }}
              />
            ))}
          </View>
          <Text style={styles.rowLabel}>Vehicles</Text>
          <View style={styles.chips}>
            {VEHICLE_TECHNIQUES.map((v) => (
              <Chip
                key={v.value}
                label={v.label}
                on={vehicles === v.value}
                onPress={() => {
                  hapticSelection();
                  onVehicles(v.value);
                }}
              />
            ))}
          </View>
        </View>
      ) : null}
    </View>
  );
}

function Chip({ label, on, onPress }: { label: string; on: boolean; onPress: () => void }) {
  const styles = useStyles();
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityState={{ selected: on }}
      onPress={onPress}
      style={({ pressed }) => [styles.chip, on && styles.chipOn, pressed && styles.pressed]}
    >
      <Text style={[styles.chipLabel, on && styles.chipLabelOn]}>{label}</Text>
    </Pressable>
  );
}

const useStyles = themedStyles(({ colors, fontSize, fontWeight, opacity, radius, space }) => ({
  container: {
    position: 'absolute',
    top: 172, // below "Dev: place"
    right: space.lg,
    alignItems: 'flex-end',
    pointerEvents: 'box-none',
    gap: space.sm,
  },
  toggle: {
    paddingVertical: space.sm,
    paddingHorizontal: space.ml,
    borderRadius: radius.md,
    backgroundColor: colors.inverseSurface,
    opacity: 0.85,
    alignItems: 'flex-end',
  },
  toggleLabel: {
    color: colors.onInverse,
    fontSize: fontSize.footnote,
    fontWeight: fontWeight.semibold,
  },
  fps: {
    color: colors.onInverse,
    fontSize: fontSize.footnote,
    fontVariant: ['tabular-nums'],
  },
  panel: {
    borderRadius: radius.lg,
    backgroundColor: colors.surface,
    padding: space.md,
    gap: space.xs,
    maxWidth: 300,
    shadowColor: colors.shadow,
    shadowOpacity: 0.2,
    shadowRadius: 4,
    shadowOffset: { width: 0, height: 1 },
    elevation: 4,
  },
  rowLabel: {
    fontSize: fontSize.footnote,
    color: colors.textSecondary,
  },
  chips: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: space.xs,
  },
  chip: {
    paddingVertical: space.xs,
    paddingHorizontal: space.md,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
  },
  chipOn: {
    backgroundColor: colors.accent,
    borderColor: colors.accent,
  },
  chipLabel: {
    fontSize: fontSize.footnote,
    color: colors.text,
  },
  chipLabelOn: {
    color: colors.onAccent,
    fontWeight: fontWeight.semibold,
  },
  pressed: {
    opacity: opacity.pressed,
  },
}));
