# Plan: a 3-D "Universe" view next to the Sky Atlas

Status: implemented 2026-12-12 (phases 1–5), not yet committed. The open questions were taken at their proposed defaults (see the end). One deliberate change from the design below: the zoom mapping reaches true scale at a 4 kly camera distance instead of ≥ 20 kly, so the near distance shells (10–3000 ly) can be seen at all (`lib/universe/zoom.ts`).

## Goal

A new **Universe** view that shows the user's public pictures in 3-D, as [PhotonLog](https://github.com/cgonpa/PhotonLog)'s Universe view does. You start inside the sky, step outside it to see a globe, then keep zooming out until every target sits at its true distance from the Sun: the Pleiades in the Milky Way's disc, M13 up in the halo, M31 and M33 in the Local Group, and so on.

The Sky Atlas stays as it is. It remains the precise 2-D view (WCS footprints, FITS previews, catalog overlay) and the landing view. The Universe view is a second "Visualize" tab, and each view links to the other.

Out of scope: everything PhotonLog does for night planning ("Today 22:00" horizon sky, altitude and year charts, the wishlist, online lookup of new targets), plus its Solar System view, Instagram export, cards and videos.

## How PhotonLog does it

Studied from a clone of `cgonpa/PhotonLog` at HEAD on 2026-12-11. The view is one page, `photonlog/web/static/universe.{html,js,css}`: about 2,600 lines of plain JS on **three.js r170**, with a Python server that sends the target list as JSON. Its sky data comes from **d3-celestial**: stars to magnitude 6, constellation lines and the Milky Way outline. A Python script (`web/assets.py`) downloads it on first start and converts it.

### 1. One frame: galactic coordinates in light years

- The scene is in **galactic coordinates**. The Sun is at the origin and **1 scene unit = 1 light year**. The Milky Way's plane is the horizontal XZ plane, and +Y is the north galactic pole.
- The direction for (l, b) is `(cos b·cos l, sin b, −cos b·sin l)`. RA/Dec go through the standard J2000 equatorial-to-galactic rotation matrix.
- The Galactic Center is at l = 0, 26,500 ly away. M31 is a fixed point at 2.54 Mly.
- Every layer is drawn with **additive blending and the depth test off**, so it doesn't matter that distances range from 10 ly to 10⁹ ly. There is no z-fighting and no depth-precision problem. Only the camera's near/far planes scale with the zoom: `near = D·0.002`, `far = D·10⁷`.

### 2. One zoom parameter drives everything

Scroll, pinch, the stop buttons and the distance ladder all change a single number, `z`. It maps to the camera distance `D`, the field of view, and an **unfold fraction `t`** (0 = sky globe, 1 = true scale):

| z | Camera | t |
| --- | --- | --- |
| −1 … 0 | `D = 0`: at the Sun, looking out; FOV narrows from 70° (zoom into the sky) | 0 |
| 0 … 1 | pulls back to `D = 2.6·R_G` outside the globe (`R_G = 1000 ly`); FOV 70° → 50° | 0 |
| 1 … 1.9 | `D = 2.6·R_G·10^(z−1)` (logarithmic); FOV fixed at 50° | smoothstep 0 → 1 |
| > 1.9 | the same; this is the "true scale" range, up to ~7.6 (a few hundred Mly across) | 1 |

There are three named stops: **Sky** (z = −0.25), **Globe** (z = 1) and **Universe** (z = 2.62). The view eases towards a goal `z`, yaw and pitch with exponential smoothing (`k = 1 − e^(−7.5·dt)`).

### 3. The unfolding trick

On the globe every target sits at radius `R_G`, so only its direction counts. As `t` goes from 0 to 1, each target slides along its "arrow" from the Sun to its true distance by **geometric interpolation**:

```
r(t) = R_G^(1−t) · distance^t
```

That is linear in log-distance, so near and far targets travel smoothly together. Targets with no known distance fade out as `t → 1`. The globe fades out a little faster than the targets travel (`1 − smoothstep(t/0.8)`).

### 4. The camera follows the scale

Unless a target is focused, the point the camera orbits drifts with the log of the view's size:

- the **Sun** up to ~25 kly,
- the **Galactic Center** at ~120 kly,
- then halfway to **M31** (the Local Group) from about 1 Mly to 4 Mly.

So the interesting thing is always in the middle. Double-clicking a target starts a **flight**: the focus point moves to the target while `z` eases with a small "hop" (`+ hop·sin(πs)`), so the camera zooms out and back in on the way.

### 5. Layers, and how each fades in and out

Each layer's opacity is a product of smoothsteps of `t` and of `log10(half-width of the view)`. That keeps every layer inside the range of scales where it reads well.

| Layer | How it's drawn | Shown |
| --- | --- | --- |
| Background stars (d3-celestial, mag ≤ 6) | `THREE.Points` of unit vectors, moved with the camera and scaled to `far/2` (a sky at infinity); size and brightness from magnitude, colour from B−V; Gaussian sprite in the fragment shader | always, dimmed at true scale |
| Milky Way band on the globe | a `SphereGeometry(R_G)` textured with a greyscale PNG: d3-celestial's 5 nested outline levels filled, summed and blurred (wrapping across l = 180°); the shader maps grey → bluish-to-warm colour | globe only |
| Galactic grid, celestial equator (dashed), constellation lines | `LineSegments` on the sphere; great-circle arcs subdivided every ≤ 3° | globe only |
| Far-side dimming | a shared GLSL `facing()` function: from outside the globe, points on the far hemisphere drop to 26 % brightness, using `dot(normalize(p), cam/|cam|) − R/|cam|` | globe only |
| Globe rim | a "soap bubble" Fresnel shader on a unit sphere: `pow(1 − |n·v|, power)`, so only the edge glows | fades in as the camera leaves the globe |
| Milky Way to scale | a **procedural point cloud** of ~50k points: 6 schematic log-spiral arms (12° pitch, radii after Reid et al. 2019 at the Sun's azimuth, with Gaussian scatter and a few pink HII points), a smooth exponential disc, and a bar and bulge in warm colours. Seeded PRNG, so it's identical every load. Point size in pixels ∝ `size/depth`, **capped at 7 px**, so up close it stays a field of points instead of blobs | from ~1 kly across, full by ~28 kly across |
| Disc slab | two transparent circles 100 kly wide, ±1,000 ly, plus a cylinder rim: shows whether a target is in the disc or above it | while the disc is still sparse |
| Distance shells | Fresnel spheres around the Sun at 10, 30, 100 … 10⁹ ly, each with a flat galactic ring and its celestial equator dashed; labels on the side facing the viewer | each fades in a band of view sizes (`r/V` between ~0.1 and ~0.95) |
| Galactic rings | flat circles around the Galactic Center at 10–50 kly, plus "the Sun's orbit" dashed | Milky Way scale |
| Arrows | one dynamic `LineSegments` buffer, one segment Sun → target per imaged target, with a vertex colour gradient (black at the Sun → category colour); clipped to the part in front of the camera, so a line crossing the camera plane isn't dropped | from the globe on |
| Drop lines | target → its foot on the galactic plane, plus a 20-segment circle there | Milky Way scale |
| North celestial pole | dashed line from the Sun, scaled to the view (direction only) | true scale |
| Cosmic web (optional) | ~43k 2MRS galaxies at redshift distance, Virgo/Coma collapsed to their cluster distance | from ~16 Mly across |

### 6. Targets are HTML, not WebGL

Markers, labels and photos are **DOM elements in an overlay**. Each frame, every target's position is projected with the camera, then:

- **Rings:** each imaged target gets a ring whose radius grows with integration time (`7 + 3.2·√hours`, clamped to 8–22 px).
- **Photos:** targets are pins (rings and labels); only the selected target shows its picture, in a round frame. It sits on the target when there is room (`0.6 ×` the on-screen distance to the nearest neighbour, at least 90 px, capped, and not while targets are travelling), else as a 120 px callout to the side. (Earlier every target showed its photo where there was room; that took too much space.)
- **Labels:** greedy placement, most important first, skipping any that would overlap other labels, the bars or the panel.
- **Merging:** once the Milky Way fits in a few pixels, its targets fold into one label on the Galactic Center's marker ("Milky Way · 9 of your targets"), and later the Local Group does too.
- **Edge chips:** at true scale, off-screen targets get a chip on the screen edge pointing their way ("← Andromeda Galaxy · 2.54 Mly"). Clicking a chip flies there.
- **Back side:** on the globe, targets on the far side are dimmed.

### 7. Chrome around it

- **Distance ladder** (bottom bar): an SVG log strip from 10 ly to 100 Mly+, with regions (Neighbourhood, Milky Way, Local Group, Deep sky). It has a dot per target (stacked in lanes when close) and a cursor at the current view size. Clicking or dragging jumps the zoom.
- **Minimap:** a 2-D canvas of the Milky Way face-on, showing the box currently in view.
- **Layers menu:** photos, arrows, labels, Milky Way, constellations, grid and rings, celestial lines.
- **Keys:** `1 2 3` for the stops, `+`/`-` to zoom, arrow keys to turn, Esc to go back.
- **Rendering:** on demand only. A `dirty` counter plus a "still moving" check; there is no constant 60 fps.
- **Persistence:** the view is saved (debounced) once it stops moving.

## Licence: re-implement, don't copy

PhotonLog is **GPL-3.0**; Eirin is MIT (same situation as `native-stacker.md`). Copying or translating its JS, shaders or CSS would make Eirin a derivative work. The **techniques** above aren't protected, and neither are the published science (the Reid et al. arm radii) or plain facts (distances). Rules for the implementation:

- Write all code, shaders and styles fresh from this plan. Don't open `universe.js` side by side while coding.
- Get the data from the original sources under their own licences:
  - three.js: MIT, from npm.
  - d3-celestial data: BSD-3, keep its notice.
  - Distances: SIMBAD or the literature (see below). Not from PhotonLog's `data/objects.json`.
- Credit the data in the view's footer or About, as the Atlas does.

## What Eirin already has

- `App.GetAtlasIndex` → `[]AtlasIndexEntry`: public pictures with RA/Dec, `Object`, `ImgPath`/`HQPath`. The Universe view shows the same set of pictures, only public ones, like the Atlas.
- `internal/catalog`: 180 DSOs and 69 stars (`catalog.tsv`: RA, Dec, Name, Mag, Type) with `LookupByName`. **It has no distances**, which is the main data gap.
- `/eirin/preview` and `lib/images.ts` `levelFor()`: the round photos use these at the level matching their on-screen size.
- `lib/pictures.ts` `pictureFile` (export vs HQ) and the `ui.highQuality` toggle.
- WebGL already works in our WebKitGTK webview (the Library preview uses it).
- The public gallery's `appShim.ts` / `Gallery` pattern, for later.
- `lib/atlas/labels.ts` `LabelPlacer` may be reusable for the label collision pass.

## Design for Eirin

### Backend

**1. Distances in the catalog** (`internal/catalog`)

- Add a 6th column `dist_ly` to `catalog.tsv` (empty = unknown), and `DistanceLY float64` to `Entry`.
- Fill it once for all 180 DSOs and the stars. Use a dev-only script, `scripts/catalog-distances/` (not shipped), that asks SIMBAD for each object's distance measurements and takes the median, else parallax, else redshift/H₀ for galaxies. Review the output by hand and commit the numbers.
  - Nebula distances are uncertain, so add a short `# source` comment per section.
  - The app never needs the network for this.
- Tests (`catalog_test.go`): parsing the new column; known values (M31 ≈ 2.5 Mly, M45 ≈ 444 ly, M13 ≈ 22 kly).

**2. A pure package `internal/universe`** (like `stackqueue`/`framecheck`, with no Wails and no DB):

- `Galactic(ra, dec) (l, b)`: J2000 → galactic rotation. Its test checks the Galactic Center, the north galactic pole and M31 against known l/b.
- `Resolve(picture) (Target, ok)`: picks the target and distance for a picture, in this order:
  1. a **user override** (below);
  2. `catalog.LookupByName(picture.Object)`;
  3. the **nearest catalog DSO within ~0.5°** of the picture centre (or inside its footprint when it has a WCS). This covers files whose object name isn't in the catalog.

  Otherwise the target is "direction only".
- `Group(pictures) []Target`: groups pictures of one object into one target. The key is the resolved catalog name, else the normalised `Object`. Each target has its pictures sorted newest first; the newest is shown in the ring, and the panel lists the rest. The same-spot merging from `stackqueue/nearby.go` could be reused if names alone don't group well enough.
- `Category(type)`: galaxy / nebula / cluster / star / other, for colours.

**3. Wails layer** (`internal/app/universe.go`, thin):

```go
type UniverseTarget struct {
    Key, Name, Category string
    L, B        float64 // galactic, degrees
    DistanceLY  float64 // 0 = unknown
    DistSource  string  // "catalog" | "user" | ""
    Pictures    []UniversePicture // {Path (primary), ImgPath, HQPath, Name}
    Hours       float64 // integration from lights of this object (desktop only, 0 in gallery)
    Nights      int
}
func (a *App) GetUniverse(rootPath string) []UniverseTarget
func (a *App) SetObjectDistance(object string, ly float64) error  // requireWritable
```

- Positions come from the primary frame's RA/Dec. A bare header pointing is enough here, since no footprint is needed. This differs from `GetAtlasIndex`, which drops pictures without a pixel scale.
- `Hours`/`Nights`: a store query over non-rejected lights whose `object` is one of the target's names. Optional in phase 1.
- **User overrides:** a new table `object_distances(object TEXT PRIMARY KEY, distance_ly REAL)`, set from the Universe panel ("Set distance…") for objects the catalog lacks.
  - `PruneToFinals` keeps the table (it only holds names and numbers), so the gallery gets the same distances.
  - Add a store test for that.
- Tests: `universe_test.go` with `newTestApp`, plus `skipInServer` for the setter.

### Frontend

```
frontend/src/
  components/UniverseView.svelte        — thin: data loading, props (active, gallery), overlay DOM, panel
  components/universe/
    UniversePanel.svelte                — selected target: pictures, distance, "Show on Atlas", "Open in Slideshow"
    DistanceLadder.svelte               — the log strip + cursor
    LayersMenu.svelte
  lib/universe/
    coords.ts       — eq→gal, dir(l,b), constants (R_G, GC, M31)
    zoom.ts         — z → {D, fov, t}, stops, autoFocus(D), unfold r(t): pure, no three.js
    renderer.ts     — three.js setup, on-demand loop, resize, pause when inactive / 0×0
    layers/
      stars.ts  globe.ts  disc.ts  slab.ts  shells.ts  arrows.ts  pole.ts
    shaders.ts      — the Fresnel shell, facing(), point sprites
    overlay.ts      — projection of targets, photo sizing, merge, edge chips (DOM writes batched per frame)
    controls.ts     — pointer/pinch/wheel/keys → goal {z, yaw, pitch}, flights
  lib/universe/data/
    sky.json        — stars mag ≤ 6 as [l, b, mag, bv] + constellation polylines (generated, committed)
    milkyway.png    — 2048×1024 greyscale band texture (generated, committed)
```

- **three.js** goes into `package.json` (pinned) and is only **imported dynamically** inside `UniverseView`. The Atlas landing and the background preloading of Library/Coverage don't pay for it. The view is mounted on first visit, like the others (`visited`).
- **Sky data** is generated once by a dev script (`scripts/universe-sky/`, Go):
  - It downloads d3-celestial's `stars.6.json`, `constellations.lines.json` and `mw.json` at a pinned commit.
  - It converts them to galactic coordinates.
  - It rasterises the Milky Way levels with `golang.org/x/image/vector` and a wrapped Gaussian blur.
  - It writes the two files above plus a `NOTICE` with the BSD-3 text.
  - Expected size: ~200 kB JSON and ~200 kB PNG, both committed. That keeps the app offline-first and the Docker build reproducible.
- **Mode:** add `{ value: "universe", label: "Universe", group: "visualize", hint: "Your targets in 3-D, out to their true distances" }` to `lib/shell/modes.ts`, after the Sky Atlas.
- **Cross-links:**
  - The Atlas panel gets **Show in 3-D**, which opens Universe focused on that target.
  - The Universe panel gets **Show on Atlas**, which uses the existing `onshowonatlas`, and **Open in Slideshow**.
- **Photos:** `<img src>` from `lib/images.ts` at `levelFor(photoSize)`, file from `pictureFile`, so the HQ toggle applies here too. The photo is cropped to a circle with CSS.
- **No camera layer.** Unlike the Atlas, the photos aren't placed by WCS. They're round thumbnails on the target, so rotation and scale don't matter here.
- **State:** the last stop and layer toggles are saved through `savePref` (that also works in the gallery via localStorage), under a `universe` key.
- Keyboard shortcuts must not clash with the App's `Ctrl+n` tab switching. Plain `1 2 3` are only active while the view is active.

### Public gallery (later phase)

- Add `Gallery.GetUniverse()` in `gallery_server.go`. It returns `UniverseTarget`s whose picture paths are mapped to opaque ids (`gallery.PublicPath`), with no file names and with `Hours`/`Nights` zeroed or dropped. Never return a real path (see CLAUDE.md).
- `appShim.ts` gets a matching `GetUniverse`, `GalleryHeader` a "Universe" tab, and routing gets `#/universe`.
- `UniverseView` takes a `gallery` prop, which hides "Set distance…" and anything that points into the library.

## Phases

1. **Data.** Add catalog distances (the script and the reviewed TSV), the `internal/universe` package (galactic transform, resolve, group) with tests, and `GetUniverse`. Not visible in the UI yet; checked with `just test`.
2. **Core view.** Mode tab, three.js loop, zoom/unfold math, background stars, the globe (Milky Way texture, grid, constellations, rim, far-side dimming), arrows, distance shells, DOM markers with rings, labels and photos, the stops and the ladder. This alone gives the Sky → Globe → Universe experience.
3. **Milky Way scale.** Procedural disc, slab, galactic rings, drop lines, auto-focus to the Galactic Center and Local Group, merging labels, edge chips, flights, the minimap.
4. **Polish.** Selection panel, the "Set distance…" override, cross-links with the Atlas and Slideshow, layers menu, keyboard, saved view, `prefers-reduced-motion` (no flights; jump instead).
5. **Gallery.** As above.
6. **Optional extras** (visual only, no planning):
   - the 2MRS cosmic-web backdrop (a fetched-once ~1 MB file, off by default);
   - a "replay" that brings targets in by the date they were first imaged.

Verification for 2–4: `just check`, `just lint`, and the off-screen launch/screenshot recipe (nested kwin + xdotool + ffmpeg). Take screenshots at the three stops and while zooming out, and check frame times in WebKitGTK with ~50k disc points at 2× pixel ratio.

## Open questions

Decided 2026-12-12, all at the proposed defaults: a separate Universe tab; public pictures only; integration hours on the rings from phase 1 (desktop only); manual distance override only, no SIMBAD lookup in the app; Vitest for the pure maths (`npm test`).

1. **Placement:** a separate "Universe" tab (proposed), or a 2-D/3-D toggle inside the Sky Atlas? A tab keeps the Atlas code untouched and lets each view keep its own state.
2. **Which pictures:** only public ones, like the Atlas (proposed)? Or every final on the desktop, with only public ones in the gallery?
3. **Integration hours on the rings:** worth a lights query in phase 1? Otherwise rings are one size until phase 4. The gallery can't have them either way, because the snapshot is pruned to finals.
4. **Distances for objects outside the catalog:** is the manual override enough? Or do we also want a user-triggered SIMBAD lookup from the panel? That would be desktop only, and it sends the object name to CDS.
5. Should the frontend get a test runner (Vitest) for `lib/universe/zoom.ts` and the overlay sizing? Today only Go is unit-tested, and those functions are pure enough to test cheaply.
