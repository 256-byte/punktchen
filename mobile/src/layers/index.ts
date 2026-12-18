// The layers the map draws, in drawing order (also the order of the
// switches). Transit first: it wins when markers have to move aside (task
// 7.9); vehicles move and take no part in that.
import { fountainsLayer, toiletsLayer } from './amenities';
import type { AnyMapLayer } from './registry';
import { transitLayer } from './transit';
import { vehiclesLayer } from './vehicles';

export const mapLayers: readonly AnyMapLayer[] = [
  transitLayer,
  toiletsLayer,
  fountainsLayer,
  vehiclesLayer,
];
