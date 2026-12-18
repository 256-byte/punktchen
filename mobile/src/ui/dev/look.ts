import type { MapType } from 'react-native-maps';

/** Task 10.0: the map types the dev "look" panel can switch between. */
export const MAP_TYPES: readonly { value: MapType; label: string }[] = [
  { value: 'standard', label: 'Std' },
  { value: 'mutedStandard', label: 'Muted' },
  { value: 'satellite', label: 'Sat' },
  { value: 'hybrid', label: 'Hyb' },
  { value: 'satelliteFlyover', label: 'SatFly' },
  { value: 'hybridFlyover', label: 'HybFly' },
];

export const DEFAULT_MAP_TYPE: MapType = 'standard';

/** Task 11.3: how the dev vehicle spike draws the moving markers. */
export type VehicleTechnique = 'off' | 'tick1' | 'tick5' | 'animated' | 'reanimated';

export const VEHICLE_TECHNIQUES: readonly { value: VehicleTechnique; label: string }[] = [
  { value: 'off', label: 'Off' },
  { value: 'tick1', label: 'State 1 Hz' },
  { value: 'tick5', label: 'State 5 Hz' },
  { value: 'animated', label: 'AnimRegion' },
  { value: 'reanimated', label: 'Reanimated' },
];
