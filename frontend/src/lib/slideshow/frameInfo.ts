// ── Basic metadata for the slideshow's info card ────────────────────────────
// Processed images are usually exports (PNG/JPEG/TIFF) with no FITS header, so
// most of what the card shows comes from the file name — Seestar names look
// like "Stacked_30_M 42_10.0s_IRCUT_20240101-221530.jpg". Whatever the name
// doesn't say falls back to what the indexer read from the file.

import type * as app from "$models/app";

export interface FrameInfo {
  title: string;
  /** Label/value pairs, only for what could be worked out. */
  rows: [label: string, value: string][];
}

interface NameMeta {
  telescope?: string;
  /** Number of stacked subs, when the name says so. */
  subs?: number;
  /** Exposure of one sub, seconds. */
  subExposure?: number;
  filter?: string;
  /** Local calendar date as [year, month, day]. */
  date?: [number, number, number];
}

const FILTER_LABELS: Record<string, string> = { ircut: "IR-cut", "ir-cut": "IR-cut" };

/** Reads whatever the file name reveals; everything is optional. */
export function parseFrameName(fileName: string): NameMeta {
  const stem = fileName.replace(/\.[A-Za-z0-9]{2,5}$/, "");
  const meta: NameMeta = {};

  const scope = stem.match(/(?<![A-Za-z0-9])(S50|S30)(?:[\s_-]?(Pro))?(?![A-Za-z0-9])/i);
  if (scope) meta.telescope = `${scope[1].toUpperCase()}${scope[2] ? " Pro" : ""}`;

  // "30x10s" in one go, else "Stacked_30_" for the count and "10.0s" for the exposure.
  const combined = stem.match(
    /(?<![A-Za-z0-9])(\d+)\s?[x×]\s?(\d+(?:\.\d+)?)\s?s(?:ecs?)?(?![A-Za-z])/i,
  );
  if (combined) {
    meta.subs = Number(combined[1]);
    meta.subExposure = Number(combined[2]);
  } else {
    const count = stem.match(/^(?:stacked|stack|sum)[_\s-](\d+)(?![\d.])/i);
    if (count) meta.subs = Number(count[1]);
    const exp = stem.match(/(?<![A-Za-z0-9.])(\d+(?:\.\d+)?)\s?s(?:ecs?)?(?![A-Za-z])/);
    if (exp) meta.subExposure = Number(exp[1]);
  }

  const filter = stem.match(/(?<![A-Za-z0-9])(IR-?CUT|LP|DUO-?BAND)(?![A-Za-z0-9])/i);
  if (filter) {
    const key = filter[1].toLowerCase();
    meta.filter = FILTER_LABELS[key] ?? filter[1].toUpperCase();
  }

  const date = stem.match(
    /(?<!\d)((?:19|20)\d{2})[-_]?(0[1-9]|1[0-2])[-_]?(0[1-9]|[12]\d|3[01])(?!\d)/,
  );
  if (date) meta.date = [Number(date[1]), Number(date[2]), Number(date[3])];

  return meta;
}

/** "S50 Pro_8dc7900b" → "S50 Pro": Seestar firmware appends the serial after an underscore. */
export function scopeLabel(telescope: string): string {
  const m = telescope.match(/^(.+)_[0-9a-f]{4,}$/i);
  return m ? m[1] : telescope;
}

/**
 * The telescope to show for an image: what its file name says (Seestar exports
 * carry "S50"/"S30 Pro"), else the FITS TELESCOP header without the serial.
 */
export function telescopeLabel(fileName: string, telescope: string): string | undefined {
  return parseFrameName(fileName).telescope ?? (telescope ? scopeLabel(telescope) : undefined);
}

export function formatDuration(totalSeconds: number): string {
  const s = Math.round(totalSeconds);
  if (s < 60) return `${s} s`;
  if (s < 3600) {
    const m = Math.floor(s / 60);
    return s % 60 === 0 ? `${m} min` : `${m} min ${s % 60} s`;
  }
  const minutes = Math.round(s / 60);
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  return m === 0 ? `${h} h` : `${h} h ${m} min`;
}

/** How long a picture was exposed: what its details show. */
export interface Exposure {
  /** Stacked subs; 0 when unknown. */
  subs: number;
  /** One sub's seconds; 0 when unknown or not all alike. */
  subExposure: number;
  /** Total seconds; 0 when unknown. */
  exposure: number;
}

/** "30 × 10 s = 5 min", "186 subs = 1 h" when they differ in length, or just the total. */
export function exposureText(e: Exposure): string | undefined {
  if (!(e.exposure > 0)) return undefined;
  const total = formatDuration(e.exposure);
  if (!(e.subs > 1)) return total;
  return e.subExposure > 0
    ? `${e.subs} × ${formatDuration(e.subExposure)} = ${total}`
    : `${e.subs} subs = ${total}`;
}

/**
 * A finished file's exposure, by the rules of gallery.Describe (Go): the
 * header's total when it has one, since a name like "186x10sec" is wrong for a
 * stack of 10 s and 20 s subs; else what the name says.
 */
function frameExposure(f: app.LibraryFrame, name: NameMeta): Exposure {
  const subs = name.subs ?? 0;
  const sub = name.subExposure ?? 0;
  if (f.livetime > 0) {
    const n = subs || f.stackCount;
    const each = sub || f.expTime;
    const alike = Math.abs(n * each - f.livetime) <= 0.01 * f.livetime;
    return { subs: n, subExposure: alike ? each : 0, exposure: f.livetime };
  }
  return { subs, subExposure: sub, exposure: (subs || 1) * sub || f.expTime };
}

/** "2024-01-01" as a calendar day, whatever the viewer's time zone. */
export function formatDay(iso: string): string {
  const day = dateFromHeader(iso);
  return day ? formatDate(day) : iso;
}

function formatDate([y, m, d]: [number, number, number]): string {
  // Built from local components so the day never shifts with the time zone.
  return new Date(y, m - 1, d).toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });
}

/** The DATE-OBS calendar day ("2024-01-01T22:15:30" → [2024, 1, 1]). */
function dateFromHeader(dateObs: string): [number, number, number] | undefined {
  const m = dateObs.match(/^(\d{4})-(\d{2})-(\d{2})/);
  return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : undefined;
}

function stripExtension(fileName: string): string {
  return fileName.replace(/\.[A-Za-z0-9]{2,5}$/, "");
}

export function describeFrame(f: app.LibraryFrame): FrameInfo {
  const name = parseFrameName(f.fileName);
  const rows: FrameInfo["rows"] = [];

  const telescope = telescopeLabel(f.fileName, f.telescope);
  if (telescope) rows.push(["Telescope", telescope]);

  const exposure = exposureText(frameExposure(f, name));
  if (exposure) rows.push(["Exposure", exposure]);

  const date = name.date ?? dateFromHeader(f.dateObs);
  if (date) rows.push(["Date", formatDate(date)]);

  const filter = name.filter ?? (f.filter || undefined);
  if (filter) rows.push(["Filter", filter]);

  return { title: f.object || stripExtension(f.fileName), rows };
}
