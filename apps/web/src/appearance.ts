import { fontFamilies, fontStack, type FontFamily } from "../../shared-ui/font-options";

export { fontFamilies, fontStack, type FontFamily };

// The same appearance model as the desktop client (apps/desktop/frontend/src/appearance.ts):
// built-in themes only, with font, size and stage backdrop chosen independently.
export const builtinThemes = ["light", "dark", "navy", "beige", "brown", "purple"] as const;
export type BuiltinTheme = (typeof builtinThemes)[number];
export const stageBackdrops = ["rings", "mountains", "pines", "clouds", "horizon", "city", "stars", "plain"] as const;
export type StageBackdrop = (typeof stageBackdrops)[number];
export const fontSizes = [14, 15, 16, 17, 18] as const;
export type FontSize = (typeof fontSizes)[number];

type PaletteToken = "window" | "card" | "cardStrong" | "line" | "text" | "muted" | "accent" | "accentBlue" | "danger" | "warning" | "onAccent";
export type ThemePalette = Record<PaletteToken, string>;

// Swatch colours for the theme gallery; the page itself reads apps/shared-ui/theme-palettes.css.
export const themePalettes: Record<BuiltinTheme, ThemePalette> = {
  light: { window: "#d1d7dd", card: "#f2f4f7", cardStrong: "#e1e6ec", line: "#d4dae2", text: "#1f2630", muted: "#586373", accent: "#21785e", accentBlue: "#3d62a0", danger: "#b8394b", warning: "#875f0f", onAccent: "#ffffff" },
  dark: { window: "#0d0f12", card: "#15181e", cardStrong: "#1e222a", line: "#292e38", text: "#f1f2f3", muted: "#9399a5", accent: "#4bc49a", accentBlue: "#ff7942", danger: "#ff5672", warning: "#f2c35d", onAccent: "#10261f" },
  navy: { window: "#0b1426", card: "#121e36", cardStrong: "#1b2a48", line: "#2a3d62", text: "#e8eefb", muted: "#94a3c0", accent: "#4cc9f0", accentBlue: "#5b9bff", danger: "#ff6b81", warning: "#f5d06f", onAccent: "#06202b" },
  beige: { window: "#d8cfc1", card: "#f5f0e8", cardStrong: "#e7dfd2", line: "#d8cdbd", text: "#2d261e", muted: "#6a5e4f", accent: "#2f7a55", accentBlue: "#a1572c", danger: "#b4383f", warning: "#87590b", onAccent: "#ffffff" },
  brown: { window: "#15100c", card: "#1e1712", cardStrong: "#2a211a", line: "#3a2e25", text: "#f3eae0", muted: "#ae9d8c", accent: "#8fc48a", accentBlue: "#e4a35f", danger: "#f07f73", warning: "#f2d06b", onAccent: "#1f1409" },
  purple: { window: "#110e19", card: "#191523", cardStrong: "#241e32", line: "#342c46", text: "#f0ecf8", muted: "#a69db9", accent: "#5fd4a8", accentBlue: "#a98bff", danger: "#ff6f8d", warning: "#f3cc6b", onAccent: "#170f2b" },
};

export type Appearance = { theme: BuiltinTheme; fontFamily: FontFamily; fontSize: FontSize; stageBackdrop: StageBackdrop };

const storageKey = "sonoryx.web.appearance";
const motionKey = "sonoryx.web.reduceMotion";
const defaults: Appearance = { theme: "dark", fontFamily: "default", fontSize: 16, stageBackdrop: "rings" };

export function loadAppearance(): Appearance {
  try {
    const value = JSON.parse(localStorage.getItem(storageKey) ?? "{}");
    return {
      theme: builtinThemes.find((theme) => theme === value?.theme) ?? defaults.theme,
      fontFamily: fontFamilies.find((font) => font === value?.fontFamily) ?? defaults.fontFamily,
      fontSize: fontSizes.find((size) => size === value?.fontSize) ?? defaults.fontSize,
      stageBackdrop: stageBackdrops.find((backdrop) => backdrop === value?.stageBackdrop) ?? defaults.stageBackdrop,
    };
  } catch {
    return defaults;
  }
}

function chevron(color: string): string {
  const hex = color.trim().match(/^#([0-9a-f]{6})$/i);
  const stroke = hex ? `%23${hex[1]}` : "%2389a1b9";
  return `url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='8' viewBox='0 0 12 8'%3E%3Cpath d='M1.2 1.5 6 6.3 10.8 1.5' fill='none' stroke='${stroke}' stroke-width='1.7' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E")`;
}

export function applyAppearance(value: Appearance, save = true) {
  const root = document.documentElement;
  root.dataset.theme = value.theme;
  root.dataset.font = value.fontFamily === "default" ? "default" : "selected";
  if (value.fontFamily === "default") root.style.removeProperty("--font-family");
  else root.style.setProperty("--font-family", fontStack(value.fontFamily));
  root.style.setProperty("--font-size", `${value.fontSize}px`);
  const palette = themePalettes[value.theme];
  root.style.setProperty("--field-chevron", chevron(palette.muted));
  root.style.setProperty("--field-chevron-active", chevron(palette.text));
  if (!save) return;
  try { localStorage.setItem(storageKey, JSON.stringify(value)); } catch { /* The look applies to this page. */ }
}

// "Turn off animations": the desktop CSS reads :root[data-reduce-motion].
export function loadReduceMotion(): boolean {
  try { return localStorage.getItem(motionKey) === "true"; } catch { return false; }
}

export function applyReduceMotion(enabled: boolean, save = true) {
  if (enabled) document.documentElement.dataset.reduceMotion = "true";
  else delete document.documentElement.dataset.reduceMotion;
  if (!save) return;
  try { localStorage.setItem(motionKey, String(enabled)); } catch { /* The choice lasts for this page. */ }
}
