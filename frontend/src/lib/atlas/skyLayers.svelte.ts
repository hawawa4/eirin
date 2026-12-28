// ── Sky layers: labels, constellations, Milky Way ───────────────────────────
// One state for the Sky Atlas and Coverage, so a layer switched in one is
// switched in the other, and its data is loaded once.

import type { ActionMenuItem } from "../shell/menu";
import { toast } from "../toast.svelte";
import { ui } from "../uiState.svelte";
import type { Figures } from "./constellations";
import { loadFigures, loadMilkyWay } from "./guides";
import type { SkyCube } from "./milkyWay";

class SkyLayers {
  showLabels = $state(true);
  #figures = $state.raw<Figures | null>(null);
  #milkyWay = $state.raw<SkyCube | null>(null);
  #figuresLoading = false;
  #milkyWayLoading = false;

  /** The constellation figures to draw; null when off or not loaded yet. */
  get figures(): Figures | null {
    return ui.atlasConstellations ? this.#figures : null;
  }

  /** The Milky Way to draw; null when off or not loaded yet. */
  get milkyWay(): SkyCube | null {
    return ui.atlasMilkyWay ? this.#milkyWay : null;
  }

  /** Loads the data of the layers that are on. Call from an effect of the visible view. */
  load(): void {
    if (ui.atlasConstellations && !this.#figures && !this.#figuresLoading) {
      this.#figuresLoading = true;
      loadFigures()
        .then((f) => (this.#figures = f))
        .catch((err) => toast.error(`Couldn't load the constellations: ${String(err)}`))
        .finally(() => (this.#figuresLoading = false));
    }
    if (ui.atlasMilkyWay && !this.#milkyWay && !this.#milkyWayLoading) {
      this.#milkyWayLoading = true;
      loadMilkyWay()
        .then((m) => (this.#milkyWay = m))
        .catch((err) => toast.error(`Couldn't load the Milky Way: ${String(err)}`))
        .finally(() => (this.#milkyWayLoading = false));
    }
  }

  /** The show/hide items of the empty sky's right-click menu. */
  menuItems(): ActionMenuItem[] {
    return [
      {
        label: this.showLabels ? "Hide labels" : "Show labels",
        run: () => (this.showLabels = !this.showLabels),
      },
      {
        label: ui.atlasConstellations ? "Hide constellations" : "Show constellations",
        run: () => (ui.atlasConstellations = !ui.atlasConstellations),
      },
      {
        label: ui.atlasMilkyWay ? "Hide Milky Way" : "Show Milky Way",
        run: () => (ui.atlasMilkyWay = !ui.atlasMilkyWay),
      },
    ];
  }
}

export const skyLayers = new SkyLayers();
