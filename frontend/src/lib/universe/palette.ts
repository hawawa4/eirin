// ── Universe colours ────────────────────────────────────────────────────────
// Targets are coloured by what they are. WebGL layers take the RGB floats
// (the red theme reddens them in the shaders); the HTML overlay takes CSS
// colours, per theme.

import type { Theme } from "../types";

export type Category = "galaxy" | "nebula" | "cluster" | "star" | "other";

const RGB: Record<Category, [number, number, number]> = {
  galaxy: [1.0, 0.74, 0.46],
  nebula: [1.0, 0.48, 0.62],
  cluster: [0.56, 0.76, 1.0],
  star: [1.0, 0.94, 0.66],
  other: [0.62, 0.9, 0.74],
};

const RED_CSS: Record<Category, string> = {
  galaxy: "#ff9a6a",
  nebula: "#ff6a5a",
  cluster: "#e07a60",
  star: "#ffb48a",
  other: "#d88870",
};

export const CATEGORY_LABEL: Record<Category, string> = {
  galaxy: "Galaxy",
  nebula: "Nebula",
  cluster: "Star cluster",
  star: "Star",
  other: "Other",
};

export function asCategory(s: string): Category {
  return s in RGB ? (s as Category) : "other";
}

export function categoryRgb(c: string): [number, number, number] {
  return RGB[asCategory(c)];
}

export function categoryCss(c: string, theme: Theme): string {
  const cat = asCategory(c);
  if (theme === "red") return RED_CSS[cat];
  const [r, g, b] = RGB[cat];
  return `rgb(${Math.round(r * 255)} ${Math.round(g * 255)} ${Math.round(b * 255)})`;
}
