/** Semantic theme tokens from specs/gandhi_gravity_design_system.md (Default Dark). */
export interface ThemeTokens {
  background: string;
  foreground: string;
  sidebar: string;
  sidebarStrong: string;
  card: string;
  cardBorder: string;
  cardBorderStrong: string;
  primary: string;
  primaryForeground: string;
  codeForeground: string;
  bgMuted: string;
  link: string;
  success: string;
  warning: string;
  error: string;
  homeGlow: string;
  wallpapers: { home?: string; chat?: string; chatColumn?: string };
}

export const defaultDarkTokens: ThemeTokens = {
  background: "#070708",
  foreground: "#FFFFFF",
  sidebar: "#0E0E10",
  sidebarStrong: "#141417",
  card: "#141417",
  cardBorder: "#232329",
  cardBorderStrong: "#26262C",
  primary: "#2F71E3",
  primaryForeground: "#FFFFFF",
  codeForeground: "#A1A1AA",
  bgMuted: "#FFFFFF0A",
  link: "#7C5CFF",
  success: "#22C55E",
  warning: "#F59E0B",
  error: "#FF5449",
  homeGlow: "#2F71E333",
  wallpapers: {},
};

function channel(v: number): number {
  const c = v / 255;
  return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
}

export function relativeLuminance(hex: string): number {
  const s = hex.replace("#", "");
  const r = parseInt(s.slice(0, 2), 16);
  const g = parseInt(s.slice(2, 4), 16);
  const b = parseInt(s.slice(4, 6), 16);
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

export function contrastRatio(a: string, b: string): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  const [hi, lo] = la > lb ? [la, lb] : [lb, la];
  return (hi + 0.05) / (lo + 0.05);
}
