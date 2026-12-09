import { describe, expect, it } from 'vitest';
import { PANEL_MAX_HEIGHT, panelTargetHeight } from './panelSize';

describe('panelTargetHeight', () => {
  it('returns null before the panel body has a positive finite height', () => {
    expect(panelTargetHeight(0, 8)).toBeNull();
    expect(panelTargetHeight(-10, 8)).toBeNull();
    expect(panelTargetHeight(Number.NaN, 8)).toBeNull();
    expect(panelTargetHeight(Number.POSITIVE_INFINITY, 8)).toBeNull();
  });

  it('rounds content plus vertical padding up to whole pixels and caps at the max height', () => {
    expect(panelTargetHeight(272, 8)).toBe(280);
    expect(panelTargetHeight(272.2, 8)).toBe(281);
    expect(panelTargetHeight(272, Number.NaN)).toBe(272);
    expect(panelTargetHeight(272, -4)).toBe(272);
    expect(panelTargetHeight(432, 8)).toBe(PANEL_MAX_HEIGHT);
    expect(panelTargetHeight(600, 8)).toBe(PANEL_MAX_HEIGHT);
  });
});
