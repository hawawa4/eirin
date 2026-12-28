// ── Settings tabs ────────────────────────────────────────────────────────────
// Which tab the Settings view shows; other views can point it at the one they
// are about before opening Settings.

export type SettingsTab = "library" | "programs" | "sharing" | "agents" | "app";

export const SETTINGS_TABS: readonly { id: SettingsTab; label: string }[] = [
  { id: "library", label: "Library" },
  { id: "programs", label: "Programs" },
  { id: "sharing", label: "Sharing" },
  { id: "agents", label: "Agents" },
  { id: "app", label: "Application" },
];

export const settingsNav = $state<{ tab: SettingsTab }>({ tab: "library" });
