// ── Project frame check ─────────────────────────────────────────────────────
// The backend analyzes a project's lights with Siril (one project at a time,
// on its own when lights are added) and emits "projectcheck:progress". This
// keeps the latest progress per project folder for whichever view shows it.

import { Events } from "@wailsio/runtime";
import type * as app from "$models/app";

export const checkState = $state<{ progress: Record<string, app.ProjectCheckProgress> }>({
  progress: {},
});

/** True while the check is queued, waiting for a stack, or analyzing. */
export function isChecking(p: app.ProjectCheckProgress | null | undefined): boolean {
  return p?.phase === "queued" || p?.phase === "waiting" || p?.phase === "analyzing";
}

let listening = false;

/** Subscribes (once, for the app's lifetime) to "projectcheck:progress". */
export function ensureCheckListener(): void {
  if (listening) return;
  listening = true;
  Events.On("projectcheck:progress", (event) => {
    const p = event.data as app.ProjectCheckProgress | undefined;
    if (p?.projectFolder) checkState.progress[p.projectFolder] = p;
  });
}

/** Short labels for the issue metrics, for the summary line. */
export const ISSUE_LABELS: Record<string, string> = {
  unreadable: "unreadable",
  fwhm: "soft stars",
  stars: "few stars",
  background: "bright background",
};

/** "3 few stars · 2 soft stars": how many suspects have each kind of issue. */
export function summarizeIssues(suspects: app.FrameSuspect[]): string {
  const counts: Record<string, number> = {};
  for (const s of suspects)
    for (const i of s.issues) counts[i.metric] = (counts[i.metric] ?? 0) + 1;
  return Object.entries(counts)
    .sort((a, b) => b[1] - a[1])
    .map(([m, n]) => `${n} ${ISSUE_LABELS[m] ?? m}`)
    .join(" · ");
}
