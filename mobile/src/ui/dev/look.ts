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
