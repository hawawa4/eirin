// ── Targets as HTML over the 3-D view ───────────────────────────────────────
// Markers, labels and photos are DOM elements, positioned every frame from
// the targets' projected positions (the renderer projects them). Each target
// is a pin: a ring sized by its integration time. The selected one also shows
// its newest picture in a round frame. Labels are placed greedily, most important
// first, skipping any that would overlap. Once the Milky Way (later the Local
// Group) is only a few pixels wide, its targets fold into one label; at true
// scale, targets off screen get a chip on the screen edge pointing their way.
//
// Writes are batched: render() computes everything, then writes each changed
// style once. Nothing reads layout during a frame (label widths are measured
// with a canvas).

import type * as app from "$models/app";
import { levelFor, levelRank, previewUrl } from "../images";
import { pictureFile } from "../pictures";
import type { Theme } from "../types";
import { formatLy } from "./coords";
import { categoryCss } from "./palette";
import {
  edgePoint,
  nearestDistances,
  overlaps,
  photoAlpha,
  photoSize,
  ringRadius,
  travelAlpha,
  type Rect,
} from "./sizing";

/** Where something is on screen, or which way to look for it. */
export interface Placed {
  x: number;
  y: number;
  /** In front of the camera and inside the screen (with a margin). */
  onScreen: boolean;
  /** Camera-space x/y: which way to turn to see it (edge chips). */
  camX: number;
  camY: number;
}

/** A target as the renderer sees it this frame. */
export interface ScreenTarget extends Placed {
  key: string;
  /** 0…1: unknown distances fade out as the view unfolds. */
  alpha: number;
  /** 1 on the near side of the globe, lower on its far side. */
  facing: number;
  /** Folded into the Milky Way's or the Local Group's label. */
  merged: "mw" | "lg" | null;
}

export interface GroupLabel extends Placed {
  kind: "mw" | "lg";
  count: number;
}

function groupText(g: GroupLabel): string {
  const name = g.kind === "mw" ? "Milky Way" : "Local Group";
  return `${name} · ${g.count} of your target${g.count === 1 ? "" : "s"}`;
}

export interface Tag {
  id: string;
  text: string;
  x: number;
  y: number;
  alpha: number;
}

export interface OverlayFrame {
  t: number;
  w: number;
  h: number;
  targets: readonly ScreenTarget[];
  groups: readonly GroupLabel[];
  /** Small labels: distance shells, the Sun, the Galactic Center. */
  tags: readonly Tag[];
  /** Screen areas labels must keep clear of (panels, bars). */
  reserved: readonly Rect[];
  /** Keep edge chips this far from each edge. */
  insets: { top: number; right: number; bottom: number; left: number };
  photos: boolean;
  labels: boolean;
  /** Edge chips are shown (true scale). */
  chips: boolean;
}

interface Node {
  t: app.UniverseTarget;
  el: HTMLDivElement;
  ring: HTMLDivElement;
  photo: HTMLDivElement;
  img: HTMLImageElement;
  label: HTMLDivElement;
  dist: HTMLSpanElement;
  /** The file and level the img shows. */
  imgPath: string;
  imgLevel: number;
  nameW: number;
  distW: number;
}

/** Labels are 14px in the page's own font (see .u-overlay); measured to place them. */
const FONT_PX = 14;
const LABEL_H = 20;
/** Edge chip height. */
const CHIP_H = 26;

/** The style values each element was last given, so unchanged ones aren't rewritten. */
const written = new WeakMap<HTMLElement, Record<string, string>>();

function setStyle(el: HTMLElement, prop: string, value: string) {
  let m = written.get(el);
  if (!m) {
    m = {};
    written.set(el, m);
  }
  if (m[prop] === value) return;
  m[prop] = value;
  el.style.setProperty(prop, value);
}

export interface OverlayCallbacks {
  onhover: (key: string | null) => void;
}

/** An edge chip: an off-screen target or group (and how many more it stands for). */
interface Chip {
  /** The target's key, or the group's kind. */
  key: string;
  group: boolean;
  /** What a click flies to. */
  name: string;
  angle: number;
  text: string;
  extra: number;
  rect: Rect;
}

export class Overlay {
  private nodes = new Map<string, Node>();
  private readonly groupEls = new Map<string, { el: HTMLDivElement }>();
  private readonly chipPool: {
    el: HTMLDivElement;
    arrow: HTMLSpanElement;
    text: HTMLSpanElement;
  }[] = [];
  private readonly tagEls = new Map<string, { el: HTMLDivElement }>();
  private readonly measure = document.createElement("canvas").getContext("2d");
  selected: string | null = null;
  hovered: string | null = null;
  theme: Theme = "blue";
  hq = false;

  constructor(
    private readonly root: HTMLElement,
    private readonly cb: OverlayCallbacks,
  ) {
    if (this.measure) {
      const family = getComputedStyle(root).fontFamily || "system-ui, sans-serif";
      this.measure.font = `${FONT_PX}px ${family}`;
    }
  }

  private textWidth(s: string): number {
    return this.measure ? this.measure.measureText(s).width : s.length * 7.5;
  }

  setTargets(targets: readonly app.UniverseTarget[]) {
    const keep = new Set(targets.map((t) => t.key));
    for (const [k, n] of this.nodes) {
      if (!keep.has(k)) {
        n.el.remove();
        this.nodes.delete(k);
      }
    }
    for (const t of targets) {
      const old = this.nodes.get(t.key);
      if (old) {
        old.t = t;
        old.label.firstChild!.textContent = t.name;
        old.dist.textContent = t.distanceLy > 0 ? ` · ${formatLy(t.distanceLy)}` : "";
        old.nameW = this.textWidth(t.name);
        old.distW = this.textWidth(old.dist.textContent);
        continue;
      }
      this.nodes.set(t.key, this.createNode(t));
    }
  }

  private createNode(t: app.UniverseTarget): Node {
    const el = document.createElement("div");
    el.className = "ut";
    el.dataset.key = t.key;
    el.style.display = "none";
    const photo = document.createElement("div");
    photo.className = "ut-photo";
    const img = document.createElement("img");
    img.alt = "";
    img.decoding = "async";
    img.draggable = false;
    img.addEventListener("load", () => photo.classList.add("loaded"));
    photo.appendChild(img);
    const ring = document.createElement("div");
    ring.className = "ut-ring";
    const label = document.createElement("div");
    label.className = "ut-label";
    label.appendChild(document.createTextNode(t.name));
    const dist = document.createElement("span");
    dist.className = "ut-dist";
    dist.textContent = t.distanceLy > 0 ? ` · ${formatLy(t.distanceLy)}` : "";
    label.appendChild(dist);
    el.append(photo, ring, label);
    el.addEventListener("pointerenter", () => {
      this.hovered = t.key;
      this.cb.onhover(t.key);
    });
    el.addEventListener("pointerleave", () => {
      if (this.hovered === t.key) {
        this.hovered = null;
        this.cb.onhover(null);
      }
    });
    this.root.appendChild(el);
    return {
      t,
      el,
      ring,
      photo,
      img,
      label,
      dist,
      imgPath: "",
      imgLevel: 0,
      nameW: this.textWidth(t.name),
      distW: this.textWidth(dist.textContent),
    };
  }

  /** Importance for label placement: selected, hovered, then most hours, most pictures. */
  private rank(a: ScreenTarget, b: ScreenTarget): number {
    const sa = a.key === this.selected ? 2 : a.key === this.hovered ? 1 : 0;
    const sb = b.key === this.selected ? 2 : b.key === this.hovered ? 1 : 0;
    if (sa !== sb) return sb - sa;
    const na = this.nodes.get(a.key)!.t;
    const nb = this.nodes.get(b.key)!.t;
    return (
      nb.hours - na.hours ||
      nb.pictures.length - na.pictures.length ||
      na.name.localeCompare(nb.name, undefined, { numeric: true })
    );
  }

  render(f: OverlayFrame) {
    const shown = f.targets.filter(
      (s) => s.onScreen && !s.merged && s.alpha > 0.02 && this.nodes.has(s.key),
    );
    const showDist = f.t > 0.5;

    // Targets are pins (rings); only the selected one shows its picture: on
    // the target when there's room around it, else to the side.
    const near = nearestDistances(shown.map((s) => [s.x, s.y] as const));
    const travel = travelAlpha(f.t);
    const plan = new Map<string, { size: number; photoA: number; r: number; callout: boolean }>();
    shown.forEach((s, i) => {
      const n = this.nodes.get(s.key)!;
      const r = ringRadius(n.t.hours);
      let size = 0;
      let photoA = 0;
      let callout = false;
      if (s.key === this.selected && f.photos && n.t.pictures.length > 0) {
        size = photoSize(near[i]);
        if (size < 90 || photoAlpha(size) * travel < 0.99) {
          callout = true;
          size = 120;
        }
        photoA = 1;
      }
      plan.set(s.key, { size, photoA, r, callout });
    });

    // Edge chips first: labels keep clear of them.
    const chips = this.layoutChips(f);

    // Labels, greedily, most important first.
    const placed: Rect[] = [...f.reserved, ...chips.map((c) => c.rect)];
    const labelAt = new Map<string, { x: number; y: number }>();
    if (f.labels) {
      for (const s of [...shown].sort((a, b) => this.rank(a, b))) {
        const n = this.nodes.get(s.key)!;
        const p = plan.get(s.key)!;
        const focus = s.key === this.selected || s.key === this.hovered;
        if (!focus && (s.facing < 0.6 || s.alpha < 0.4)) continue;
        const w = n.nameW + (showDist ? n.distW : 0) + 10;
        const rad = p.photoA > 0.3 && !p.callout ? Math.max(p.r, p.size / 2) : p.r;
        const tries: [number, number][] = [
          [rad + 4, -LABEL_H / 2],
          [-rad - 4 - w, -LABEL_H / 2],
          [-w / 2, rad + 3],
          [-w / 2, -rad - 3 - LABEL_H],
        ];
        for (const [dx, dy] of tries) {
          const rect = { x: s.x + dx, y: s.y + dy, w, h: LABEL_H };
          const inside = rect.x >= 0 && rect.y >= 0 && rect.x + w <= f.w && rect.y + LABEL_H <= f.h;
          if ((inside || focus) && (focus || !placed.some((o) => overlaps(o, rect)))) {
            placed.push(rect);
            labelAt.set(s.key, { x: dx, y: dy });
            break;
          }
        }
      }
    }

    // Write every target.
    const visible = new Set(shown.map((s) => s.key));
    for (const s of f.targets) {
      const n = this.nodes.get(s.key);
      if (!n) continue;
      if (!visible.has(s.key)) {
        setStyle(n.el, "display", "none");
        continue;
      }
      const p = plan.get(s.key)!;
      const color = categoryCss(n.t.category, this.theme);
      const selected = s.key === this.selected;
      setStyle(n.el, "display", "block");
      setStyle(n.el, "transform", `translate(${s.x.toFixed(1)}px, ${s.y.toFixed(1)}px)`);
      setStyle(n.el, "opacity", (s.alpha * (selected ? 1 : 0.35 + 0.65 * s.facing)).toFixed(3));
      setStyle(n.el, "--c", color);
      setStyle(n.el, "z-index", selected ? "3" : s.key === this.hovered ? "2" : "1");
      n.el.classList.toggle("selected", selected);
      setStyle(n.ring, "width", `${(p.r * 2).toFixed(1)}px`);
      setStyle(n.ring, "height", `${(p.r * 2).toFixed(1)}px`);

      // Photo.
      if (p.photoA > 0.01 && n.t.pictures.length > 0) {
        const pic = n.t.pictures[0];
        const file = pictureFile(pic, this.hq).path;
        const level = levelFor(p.size);
        if (file !== n.imgPath || levelRank(level) > levelRank(n.imgLevel)) {
          n.imgPath = file;
          n.imgLevel = level;
          n.photo.classList.remove("loaded");
          n.img.src = previewUrl(file, level, 0);
        }
        setStyle(n.photo, "display", "block");
        setStyle(n.photo, "width", `${p.size.toFixed(1)}px`);
        setStyle(n.photo, "height", `${p.size.toFixed(1)}px`);
        setStyle(n.photo, "opacity", p.photoA.toFixed(3));
        n.photo.classList.toggle("callout", p.callout);
        setStyle(
          n.photo,
          "transform",
          p.callout
            ? `translate(${(p.r + 10).toFixed(1)}px, ${(-p.size - p.r - 10).toFixed(1)}px)`
            : `translate(${(-p.size / 2).toFixed(1)}px, ${(-p.size / 2).toFixed(1)}px)`,
        );
      } else {
        setStyle(n.photo, "display", "none");
      }

      // Label.
      const at = labelAt.get(s.key);
      if (at) {
        setStyle(n.label, "display", "block");
        setStyle(n.label, "transform", `translate(${at.x.toFixed(1)}px, ${at.y.toFixed(1)}px)`);
        setStyle(n.dist, "display", showDist ? "inline" : "none");
      } else {
        setStyle(n.label, "display", "none");
      }
    }

    this.renderGroups(f, placed);
    this.writeChips(chips);
    this.renderTags(f, placed);
  }

  private renderGroups(f: OverlayFrame, placed: Rect[]) {
    const seen = new Set<string>();
    for (const g of f.groups) {
      if (!g.onScreen || g.count === 0) continue;
      seen.add(g.kind);
      let e = this.groupEls.get(g.kind);
      if (!e) {
        const el = document.createElement("div");
        el.className = "ug";
        el.dataset.group = g.kind;
        this.root.appendChild(el);
        e = { el };
        this.groupEls.set(g.kind, e);
      }
      const text = groupText(g);
      if (e.el.textContent !== text) e.el.textContent = text;
      setStyle(e.el, "display", "block");
      setStyle(e.el, "transform", `translate(${g.x.toFixed(1)}px, ${g.y.toFixed(1)}px)`);
      placed.push({ x: g.x + 12, y: g.y - LABEL_H / 2, w: this.textWidth(text) + 12, h: LABEL_H });
    }
    for (const [k, e] of this.groupEls) if (!seen.has(k)) setStyle(e.el, "display", "none");
  }

  /** Places a chip at the screen edge for each off-screen target (merging neighbours). */
  private layoutChips(f: OverlayFrame): Chip[] {
    const chips: Chip[] = [];
    if (f.chips) {
      const off: { key: string; group: boolean; name: string; text: string; at: Placed }[] = [];
      // The way back to the Milky Way first, then the targets.
      for (const g of f.groups) {
        if (g.onScreen || g.count === 0) continue;
        const text = groupText(g);
        off.push({ key: g.kind, group: true, name: text.split(" · ")[0], text, at: g });
      }
      const targets = f.targets.filter(
        (s) => !s.onScreen && !s.merged && s.alpha > 0.5 && this.nodes.has(s.key),
      );
      for (const s of targets.sort((a, b) => this.rank(a, b))) {
        const { t } = this.nodes.get(s.key)!;
        const text = `${t.name}${t.distanceLy > 0 ? ` · ${formatLy(t.distanceLy)}` : ""}`;
        off.push({ key: s.key, group: false, name: t.name, text, at: s });
      }
      const ins = f.insets;
      for (const { key, group, name, text, at } of off) {
        // Screen direction from the centre (camera-space y is up, screen y down).
        const dx = at.camX;
        const dy = -at.camY;
        if (Math.hypot(dx, dy) < 1e-9) continue;
        const box = { w: f.w - ins.left - ins.right, h: f.h - ins.top - ins.bottom };
        const p = edgePoint(box.w, box.h, dx, dy, 14);
        const x = p.x + ins.left;
        const y = p.y + ins.top;
        // Room for a "+N" too, should it stand for more.
        const w = this.textWidth(text) + 30 + this.textWidth(" +9");
        // Keep the chip on screen, its arrow end at the edge point.
        const rx = Math.min(Math.max(x - w / 2, ins.left), f.w - ins.right - w);
        const ry = Math.min(Math.max(y - CHIP_H / 2, ins.top), f.h - ins.bottom - CHIP_H);
        const rect = { x: rx, y: ry, w, h: CHIP_H };
        // The minimap sits in a corner: chips go above it.
        const under = f.reserved.find((r) => overlaps(r, rect));
        if (under) rect.y = Math.max(ins.top, under.y - CHIP_H - 6);
        const hit = chips.find((c) => overlaps(c.rect, rect, 4));
        if (hit) {
          hit.extra++;
          continue;
        }
        if (chips.length >= 10) break;
        const angle = Math.atan2(dy, dx);
        chips.push({ key, group, name, angle, text, extra: 0, rect });
      }
    }
    return chips;
  }

  private writeChips(chips: Chip[]) {
    while (this.chipPool.length < chips.length) {
      const el = document.createElement("div");
      el.className = "uc";
      const arrow = document.createElement("span");
      arrow.className = "uc-arrow";
      arrow.textContent = "➜";
      const text = document.createElement("span");
      el.append(arrow, text);
      this.root.appendChild(el);
      this.chipPool.push({ el, arrow, text });
    }
    this.chipPool.forEach((c, i) => {
      const chip = chips[i];
      if (!chip) {
        setStyle(c.el, "display", "none");
        return;
      }
      const text = chip.extra > 0 ? `${chip.text} +${chip.extra}` : chip.text;
      if (c.text.textContent !== text) c.text.textContent = text;
      if (chip.group) {
        c.el.dataset.group = chip.key;
        delete c.el.dataset.key;
      } else {
        c.el.dataset.key = chip.key;
        delete c.el.dataset.group;
      }
      c.el.title = `Fly to ${chip.name}`;
      setStyle(c.el, "display", "flex");
      setStyle(
        c.el,
        "transform",
        `translate(${chip.rect.x.toFixed(1)}px, ${chip.rect.y.toFixed(1)}px)`,
      );
      setStyle(c.arrow, "transform", `rotate(${((chip.angle * 180) / Math.PI).toFixed(1)}deg)`);
    });
  }

  private renderTags(f: OverlayFrame, placed: Rect[]) {
    const seen = new Set<string>();
    for (const tag of f.tags) {
      if (tag.alpha < 0.05) continue;
      const rect = { x: tag.x + 4, y: tag.y - 8, w: this.textWidth(tag.text) * 0.92 + 6, h: 16 };
      if (placed.some((o) => overlaps(o, rect))) continue;
      placed.push(rect);
      seen.add(tag.id);
      let e = this.tagEls.get(tag.id);
      if (!e) {
        const el = document.createElement("div");
        el.className = "utag";
        this.root.appendChild(el);
        e = { el };
        this.tagEls.set(tag.id, e);
      }
      if (e.el.textContent !== tag.text) e.el.textContent = tag.text;
      setStyle(e.el, "display", "block");
      setStyle(e.el, "opacity", tag.alpha.toFixed(3));
      setStyle(e.el, "transform", `translate(${tag.x.toFixed(1)}px, ${tag.y.toFixed(1)}px)`);
    }
    for (const [k, e] of this.tagEls) if (!seen.has(k)) setStyle(e.el, "display", "none");
  }

  /** Forget the loaded photos (e.g. after the HQ toggle), so they reload. */
  resetPhotos() {
    for (const n of this.nodes.values()) {
      n.imgPath = "";
      n.imgLevel = 0;
    }
  }

  dispose() {
    for (const n of this.nodes.values()) n.el.remove();
    for (const e of this.groupEls.values()) e.el.remove();
    for (const c of this.chipPool) c.el.remove();
    for (const e of this.tagEls.values()) e.el.remove();
    this.nodes.clear();
  }
}
