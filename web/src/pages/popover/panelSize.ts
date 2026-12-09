/** Maximum logical height of the tray panel; matches the desktop shell and `.pop` in app.css. */
export const PANEL_MAX_HEIGHT = 440;

/**
 * Logical height the tray panel needs for its content, rounded up to whole pixels
 * and capped at PANEL_MAX_HEIGHT. Returns null when layout has not settled yet.
 */
export function panelTargetHeight(bodyHeight: number, paddingY: number): number | null {
  if (!Number.isFinite(bodyHeight) || bodyHeight <= 0) return null;
  const pad = Number.isFinite(paddingY) && paddingY > 0 ? paddingY : 0;
  return Math.min(PANEL_MAX_HEIGHT, Math.ceil(bodyHeight + pad));
}
