import type * as app from "$models/app";
import { plural } from "../utils";

/**
 * What a queue entry (or done mark) covers, for people: "M 42 · S50 · IRCUT",
 * or "C 63 / NGC 7293 · S50 · IRCUT" when it gathers names shot at the same spot.
 */
export function queueLabel(g: {
  object: string;
  also?: string[] | null;
  telescope: string;
  filter: string;
}): string {
  const names = [g.object, ...(g.also ?? [])].join(" / ");
  return [names, g.telescope, g.filter].filter(Boolean).join(" · ");
}

/** A night (YYYY-MM-DD) as a short date: "28 Nov". */
export function formatNight(night: string): string {
  const d = new Date(night + "T12:00:00");
  if (isNaN(d.getTime())) return night;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

/** A night or RFC 3339 time as a medium date: "28 Nov 2026". */
export function formatQueueDate(value: string): string {
  const d = new Date(value.length === 10 ? value + "T12:00:00" : value);
  if (isNaN(d.getTime())) return value;
  return d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

/** The toast text summarising a CreateStackQueueProjects call. */
export function describeCreated(results: app.StackQueueCreated[]): string {
  const ok = results.filter((r) => r.project);
  if (ok.length === 1 && ok[0].project) {
    return `Created “${ok[0].project.name}” with ${plural(ok[0].added, "sub")}`;
  }
  const subs = ok.reduce((n, r) => n + r.added, 0);
  return `Created ${plural(ok.length, "project")} with ${plural(subs, "sub")}`;
}
