// The vehicles layer (Phase 11, ADR-0011): estimated positions of the
// vehicles approaching the stops around the user, moving along their timed
// paths. A switch on the map; tapping a vehicle opens its sheet.
import type { ComponentProps } from 'react';

import { parsePath } from '@/core/vehicles';

import { defineLayer, type MapLayer } from '../registry';
import { type Vehicle, VehicleMarker } from './VehicleMarker';
import { VehicleSheet } from './VehicleSheet';

function Marker({ feature, onPress }: ComponentProps<MapLayer<Vehicle>['Marker']>) {
  return <VehicleMarker feature={feature} onPress={onPress} />;
}

export const vehiclesLayer = defineLayer<Vehicle>({
  id: 'vehicles',
  toggle: { label: 'Vehicles', accessibilityLabel: 'Vehicles, estimated positions' },
  // Not kept apart from the bubbles: they move, and a bubble never moves for them.
  moving: true,
  // A path the app cannot draw is left out (the contract rules it out).
  select: (response) =>
    (response.layers.vehicles?.features ?? []).filter((v) => parsePath(v.path) !== null),
  key: (v) => v.id,
  location: (v) => v.path[0]!.location,
  Marker,
  Sheet: VehicleSheet,
});
