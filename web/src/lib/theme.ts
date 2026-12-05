// SPDX-License-Identifier: AGPL-3.0-only

export const themes = ["system", "light", "dark", "contrast"] as const;
export type Theme = (typeof themes)[number];

const key = "tuplekit.theme";

export function storedTheme(): Theme {
  try {
    const v = localStorage.getItem(key);
    return (themes as readonly string[]).includes(v ?? "") ? (v as Theme) : "system";
  } catch {
    return "system";
  }
}

/** Applies a theme; "system" follows prefers-color-scheme and prefers-contrast. */
export function applyTheme(theme: Theme) {
  const root = document.documentElement;
  if (theme === "system") root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", theme);
  try {
    localStorage.setItem(key, theme);
  } catch {
    // Storage can be unavailable in private windows; the theme still applies.
  }
}
