// The part of the map on screen, as of the last finished map move. Read by
// the moving vehicle markers on each clock step, without re-rendering:
// only the vehicles on screen are animated (task 11.5 follow-up).
import { createStore } from 'zustand/vanilla';

import { type Bounds, type Region, regionBounds } from '@/core/geo';

/**
 * Share of the span added on every side: a vehicle about to come into view
 * is already gliding, and a 3D (pitched) view, which shows more towards the
 * horizon than its region, is covered.
 */
export const VIEWPORT_MARGIN = 0.25;

export interface ViewportState {
  /** Null until the map has reported its region: everything counts as on screen. */
  bounds: Bounds | null;
  setRegion(region: Region): void;
}

export function createViewportStore() {
  return createStore<ViewportState>()((set) => ({
    bounds: null,
    setRegion: (region) => set({ bounds: regionBounds(region, VIEWPORT_MARGIN) }),
  }));
}

export type ViewportStore = ReturnType<typeof createViewportStore>;

export const viewportStore = createViewportStore();
