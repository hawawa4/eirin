// ── `$app` for the gallery bundle ───────────────────────────────────────────
// The Sky Atlas and the Slideshow import their data calls from `$app`, which
// in the desktop app is the generated bindings of the whole App. The gallery
// build (vite.gallery.config.ts) points `$app` here instead: the same names,
// answered from the gallery service. Anything else the shared code imports
// but a visitor can never reach (file manager, preferences) is a stub.

import type * as app from "$models/app";
import { getCatalog, getGallery, getImageSizes, getUniverse } from "./api";
import { toAtlasEntry, toLibraryFrame } from "./adapt";

export async function GetAtlasIndex(): Promise<app.AtlasIndexEntry[]> {
  return (await getGallery()).sky.map(toAtlasEntry);
}

export function GetAtlasFrameSizes(paths: string[]) {
  return getImageSizes(paths);
}

export function GetCatalog() {
  return getCatalog();
}

/** The slideshow's pictures: every picture of the gallery, with its two files. */
export async function GetPictures(): Promise<app.LibraryFrame[]> {
  return (await getGallery()).images.map(toLibraryFrame);
}

/** The Universe view's targets (the gallery has one library: rootPath is ignored). */
export async function GetUniverse(): Promise<app.UniverseTarget[]> {
  return (await getUniverse()) ?? [];
}

// ── Not available to visitors ───────────────────────────────────────────────

const unavailable = () => Promise.reject(new Error("not available in the gallery"));

export const GetLibraryFrames = () => Promise.resolve([] as app.LibraryFrame[]);
export const RevealPath = unavailable;
export const OpenFolder = unavailable;
export const LoadPrefs = () => Promise.resolve({});
export const SetPref = () => Promise.resolve();
export const SetObjectDistance = unavailable;
