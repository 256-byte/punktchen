import { BottomSheetScrollView } from '@gorhom/bottom-sheet';
import { Text, View } from 'react-native';

import { LineBadge } from '@/layers/transit/LineBadge';
import { Attribution } from '@/ui/Attribution';
import { themedStyles } from '@/ui/theme';

import type { Vehicle } from './VehicleMarker';

/** The vehicles layer's data source (the backend's `meta.attribution` line). */
export const VEHICLES_ATTRIBUTION = ['Data: VBB (CC BY 4.0)'];

export const ESTIMATE_NOTE =
  'Positions are estimated from the departure times at the stops, not from GPS. ' +
  'A vehicle can be somewhat ahead of or behind where it is shown.';

export function sourceText(source: Vehicle['source']): string {
  return source === 'realtime'
    ? 'Live estimate: from the predicted departure times.'
    : 'Timetable only: no live data for this trip, so it is shown pale.';
}

/** A tapped vehicle: its line and direction and what its position is based on. */
export function VehicleSheet({ feature: v }: { feature: Vehicle }) {
  const styles = useStyles();
  return (
    <BottomSheetScrollView contentContainerStyle={styles.content}>
      <View style={styles.titleRow} accessible accessibilityRole="header" testID="sheet-title">
        <LineBadge direction={v} size="large" />
        <Text style={styles.title}>{v.headsign}</Text>
      </View>
      <Text style={styles.subtitle} testID="vehicle-source">
        {sourceText(v.source)}
      </Text>
      <Text style={styles.note}>{ESTIMATE_NOTE}</Text>
      <Attribution lines={VEHICLES_ATTRIBUTION} />
    </BottomSheetScrollView>
  );
}

const useStyles = themedStyles(({ colors, fontSize, fontWeight, space }) => ({
  content: {
    padding: space.xl,
    gap: space.lg,
  },
  titleRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.ml,
  },
  title: {
    flex: 1,
    fontSize: fontSize.title,
    fontWeight: fontWeight.semibold,
    color: colors.text,
  },
  subtitle: {
    fontSize: fontSize.callout,
    color: colors.text,
  },
  note: {
    fontSize: fontSize.body,
    color: colors.textSecondary,
  },
}));
