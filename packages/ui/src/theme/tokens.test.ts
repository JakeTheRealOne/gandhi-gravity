import { describe, expect, it } from "vitest";
import { contrastRatio, defaultDarkTokens } from "./tokens";

describe("design system tokens", () => {
  it("keeps body and primary contrast at WCAG AA (>=4.5)", () => {
    const t = defaultDarkTokens;
    expect(contrastRatio(t.foreground, t.background)).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio(t.primaryForeground, t.primary)).toBeGreaterThanOrEqual(4.5);
  });
  it("keeps semantic accents at >=3:1", () => {
    const t = defaultDarkTokens;
    for (const accent of [t.link, t.success, t.warning, t.error]) {
      expect(contrastRatio(accent, t.background)).toBeGreaterThanOrEqual(3);
    }
  });
});
