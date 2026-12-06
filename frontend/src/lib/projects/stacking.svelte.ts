// ── Stacking job state ───────────────────────────────────────────────────────
// The backend runs one stacking job at a time (Siril uses every core) and
// emits its state as "stacking:progress". This keeps the latest snapshot for
// whichever view shows it; the job keeps running if the view goes away.

import { Events } from "@wailsio/runtime";
import { GetStackingStatus } from "$app";
import type * as app from "$models/app";

export const stackingState = $state<{ status: app.StackingStatus | null; dismissed: boolean }>({
  status: null,
  dismissed: false,
});

export function isRunning(s: app.StackingStatus | null | undefined): boolean {
  return s?.phase === "running";
}

let listening = false;

/** Subscribes (once, for the app's lifetime) to "stacking:progress". */
export function ensureStackingListener(): void {
  if (listening) return;
  listening = true;
  Events.On("stacking:progress", (event) => {
    if (!event.data) return;
    const s = event.data as app.StackingStatus;
    if (isRunning(s) && !isRunning(stackingState.status)) stackingState.dismissed = false;
    stackingState.status = s;
  });
  void syncStackingStatus();
}

/** Re-reads the job state from the backend (after a remount or a missed event). */
export async function syncStackingStatus(): Promise<void> {
  try {
    const s = await GetStackingStatus();
    if (s && s.phase !== "idle") stackingState.status = s;
  } catch {
    /* best-effort; events still arrive */
  }
}

/** Marks a job as started locally, before its first event arrives. */
export function markStarted(project: app.Project, kind: "project" | "nights"): void {
  stackingState.dismissed = false;
  stackingState.status = {
    phase: "running",
    projectFolder: project.folder,
    projectId: project.id,
    projectName: project.name,
    kind,
    session: "",
    sessionIndex: 0,
    sessionCount: 0,
    step: "Starting Siril…",
    log: [],
    warnings: [],
    error: "",
    results: [],
    logFile: "",
    startedAt: "",
    finishedAt: "",
  };
}

/** Human labels for the weighting methods. */
export const WEIGHTING_LABELS: Record<string, string> = {
  noise: "Noise",
  nbstars: "Number of stars",
  wfwhm: "Weighted FWHM",
};

/** Seconds as "1 h 23 min" / "12 min" / "45 s". */
export function formatTotalExposure(seconds: number): string {
  if (!seconds || seconds < 0) return "—";
  const s = Math.round(seconds);
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  const rest = m % 60;
  return rest ? `${h} h ${rest} min` : `${h} h`;
}
