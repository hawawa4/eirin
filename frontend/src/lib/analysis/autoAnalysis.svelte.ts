// ── Background analysis state ────────────────────────────────────────────────
// The desktop backend analyzes the library's unanalyzed frames on its own and
// emits its state as "autoanalysis:progress"; the header pill and Settings
// read it from here.

import { Events } from "@wailsio/runtime";
import { GetAutoAnalysisStatus } from "$app";
import type * as app from "$models/app";

export const autoAnalysisState = $state<{ status: app.AutoAnalysisStatus | null }>({
  status: null,
});

/** Whether the worker is doing something worth showing (not idle or waiting). */
export function isWorking(s: app.AutoAnalysisStatus | null | undefined): boolean {
  return s?.phase === "analyzing" || s?.phase === "locating";
}

let listening = false;

/** Subscribes (once, for the app's lifetime) to "autoanalysis:progress". */
export function ensureAutoAnalysisListener(): void {
  if (listening) return;
  listening = true;
  Events.On("autoanalysis:progress", (event) => {
    if (event.data) autoAnalysisState.status = event.data as app.AutoAnalysisStatus;
  });
  void syncAutoAnalysisStatus();
}

/** Re-reads the state from the backend. */
export async function syncAutoAnalysisStatus(): Promise<void> {
  try {
    autoAnalysisState.status = await GetAutoAnalysisStatus();
  } catch {
    /* best-effort; events still arrive */
  }
}

/** One line for people: "Analyzing 120 of 2,243 frames". */
export function describeAutoAnalysis(s: app.AutoAnalysisStatus | null): string {
  if (!s) return "";
  if (!s.enabled) return "Off";
  const of = `${Math.min(s.done + 1, s.total).toLocaleString()} of ${s.total.toLocaleString()}`;
  switch (s.phase) {
    case "locating":
      return `Placing frames from their headers (${of})`;
    case "analyzing":
      return `Analyzing frame ${of}`;
    case "waiting":
      return `Paused while ${s.waitingFor} runs (${s.done.toLocaleString()} of ${s.total.toLocaleString()} done)`;
    default:
      return s.error ? `Not running: ${s.error}` : "Up to date";
  }
}
