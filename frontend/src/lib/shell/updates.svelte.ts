// ── App updates ──────────────────────────────────────────────────────────────
// One state for the startup check, its toast, the header's (i) button and
// Settings → Application, which shows the download and the restart.

import { Events } from "@wailsio/runtime";
import { CheckForUpdate, GetAppVersion, InstallUpdate, OpenReleasePage } from "$app";
import type { UpdateInfo, UpdateProgress } from "../types";
import { toast } from "../toast.svelte";

const TOAST_TIMEOUT = 5000;
/** The version of builds that aren't releases (updater.Current); they can't be updated. */
const DEV_VERSION = "dev";

export const updates = $state<{
  info: UpdateInfo | null;
  checking: boolean;
  installing: boolean;
  /** The new version is in place; it starts with the next launch. */
  installed: boolean;
  progress: UpdateProgress | null;
  error: string;
}>({
  info: null,
  checking: false,
  installing: false,
  installed: false,
  progress: null,
  error: "",
});

/** What the header's button says while an update waits, or "" when none does. */
export function pendingUpdateLabel(): string {
  const { info, installing, installed } = updates;
  if (!info?.available) return "";
  if (installed) return `Restart to use version ${info.latest}`;
  if (installing) return `Installing version ${info.latest}`;
  return `Version ${info.latest} is available`;
}

export async function checkForUpdate(): Promise<void> {
  if (updates.checking) return;
  updates.checking = true;
  updates.error = "";
  try {
    updates.info = await CheckForUpdate();
  } catch (e) {
    updates.error = String(e);
  } finally {
    updates.checking = false;
  }
}

/**
 * The check on startup: a toast when there is a new version, silence otherwise
 * (offline included). `showUpdates` opens Settings where the install is shown.
 */
export async function checkForUpdateOnStartup(showUpdates: () => void): Promise<void> {
  try {
    if ((await GetAppVersion()) === DEV_VERSION) return;
  } catch {
    return;
  }
  await checkForUpdate();
  updates.error = ""; // nobody asked for this check, so Settings shows no failure
  const info = updates.info;
  if (!info?.available || updates.installing || updates.installed) return;
  toast.info(`Eirin ${info.latest} is available`, {
    timeout: TOAST_TIMEOUT,
    action: info.canInstall
      ? {
          label: "Update",
          run: () => {
            showUpdates();
            return installUpdate();
          },
        }
      : { label: "Release page", run: () => OpenReleasePage() },
  });
}

let listening = false;

export async function installUpdate(): Promise<void> {
  if (updates.installing || updates.installed) return;
  if (!listening) {
    listening = true;
    Events.On("update:progress", (event) => {
      updates.progress = event.data as UpdateProgress;
    });
  }
  updates.installing = true;
  updates.error = "";
  updates.progress = null;
  try {
    await InstallUpdate();
    updates.installed = true;
  } catch (e) {
    updates.error = String(e);
  } finally {
    updates.installing = false;
  }
}
