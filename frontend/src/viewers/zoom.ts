export const DEFAULT_ZOOM = 1;
export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 4;
const STEP = 0.25;

export function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

export const zoomIn = (zoom: number): number => clamp(zoom + STEP, MIN_ZOOM, MAX_ZOOM);
export const zoomOut = (zoom: number): number => clamp(zoom - STEP, MIN_ZOOM, MAX_ZOOM);
