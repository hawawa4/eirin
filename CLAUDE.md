# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

This project is a Golang project that aims to create a simple but powerful library manager for astrophotography.
The project uses Go for the backend part, which in turn will use Siril for the ACTUAL astro processing, with Wails as a bridge to use Svelte for the frontend display part.
The Svelte frontend uses typescript with prettier and eslint.

The main features of the application are:

- Multiplatform
- Local, classic desktop app, no webserver
- "NAS first" approach: Your astrophotography data lives in the NAS, you handle Siril projects through symlinks on local folders
- Copy data from the Seestar onto the NAS without duplicating files (own copy logic in `internal/importer`, skips files already in the library)
- Preview autostretched FITS and delete them from the NAS/project
- Automatically handle sequence creation and management, offloading the processing to siril via cli

## Development notes

Do not put all the code into one file. Prefer a cleaner approach.

## Tool notes

Don't try and find the go binary in path. Only use the `just` commands to interact with the go binary. In general, prefer using the `just` commands over messing with "find stuff on path or other user folders".

## Commands

All development goes through `just` (see `Justfile`):

- `just dev` — live-reload dev mode (`wails3 dev`); Go recompiles on save, Vite handles Svelte HMR
- `just build` — production binary via `wails3 build PRODUCTION=true` (upper case: `production=true` silently makes a dev build), output in `bin/`
- `just build-backend` — `go build ./` only (no frontend/wails packaging)
- `just build-frontend` — `npm run build` in `frontend/` only
- `just build-gallery` — `npm run build:gallery` in `frontend/` (the public gallery's frontend, into `frontend/dist-gallery`)
- `just build-server` — headless server binary (`go build -tags server`), output `eirin-server`; run `just build-gallery` first
- `just test` — `go test ./internal/...` (all Go unit tests)
- `just test-server` — the same tests against the headless build (`-tags server`); CI runs both
- `just check` — type-check only: `go build ./...` + `npm run check` (svelte-check + tsc) in `frontend/`
- `just lint` — `staticcheck ./...` + frontend ESLint/Prettier check
- `just format` — Prettier write on `frontend/`
- `just install-frontend` / `just install-backend` — install npm deps / `go mod tidy`
- `just landing-dev` / `just landing-build` / `just landing-check` / `just landing-docker` / `just install-landing` — the landing page (see below)

To run a single Go test: `go test ./internal/store/... -run TestName` (or scope to any package path). `just test` only covers `internal/...`, not the root package.

The Justfile pins `PATH` to include `~/go/bin` and `/usr/local/go/bin` — Go tools and the Wails CLI (`wails3`) must be installed there (`just install-wails`: the CLI at the version `go.mod` uses, since it generates the bindings; run it after every Wails update, `go install honnef.co/go/tools/cmd/staticcheck@latest`).

Note: the project runs on the stable **Wails v3** (`wails3` CLI, `github.com/wailsapp/wails/v3`; Go module, CLI and `@wailsio/runtime` on the same version), not v2 — `main.go` uses the v3 `application.New` / `application.Service` API.

## Architecture

Backend is written in Go, split by responsibility under `internal/`:

```
internal/
  app/         — Wails service/handlers only (*App methods, event emission, dialogs)
  catalog/     — star catalog, annotations, moon phase math
  fits/        — FITS parsing, pixel processing, previews
  framecheck/  — project frame check: robust per-night outliers (FWHM, stars, background) with reasons
  importer/    — file scanning and copy logic
  indexer/     — FITS file detection helper
  graxpert/    — GraXpert executable detection (AI background extraction in stacking)
  gallery/     — public gallery (server build) pure logic: config, opaque ids, file-name metadata
  linkedimg/   — pictures: pairs a processed FITS with its PNG/JPEG/TIFF export (name twins + manual links)
  server/      — HTTP API server (desktop only)
  siril/       — Siril detection, execution, output parsing
  snapshot/    — library snapshot: desktop Publisher, server Loader
  stacking/    — Siril stacking pipeline (Seestar): options, night sessions, script runner; native-engine jobs (native.go)
  mcpserver/   — the MCP server for coding agents: settings file, token, access levels, frame filter/summaries, agents' setup
  nativestack/ — runs eirin-stack (the native stacker): job spec, JSON-lines events, doctor
  stackqueue/  — stack queue: objects shot on several recent nights, ready to become projects
  store/       — SQLite DB, frames, projects, prefs
  universe/    — Universe view pure logic: galactic coords, catalog/position matching, grouping pictures into targets
  updater/     — GitHub-release update check + in-place install
  windowstate/ — how the desktop window was left (maximised, size): window.json next to the DB, read before the DB opens
```

`internal/app` is the largest package by far and is where Wails-bound methods live; it wires together `store`, `importer`, `indexer`, `siril`, and `fits`. Keep new cross-cutting logic in its own package rather than growing `app` further — `app` should stay thin glue over the other packages.

Frontend is Svelte + TypeScript under `frontend/`, using Wails-autogenerated bindings in `frontend/wailsjs/` — do not hand-edit generated bindings, they're regenerated by the Wails build.

### Data flow / domain model

- All astrophotography data (subs, calibration frames, stacked/processed frames) lives in a user-designated root folder, intended to be a NAS mount. Eirin catalogs it into SQLite (`internal/store`) rather than duplicating files.
- Import: copies data from a Seestar device onto the root folder (`internal/importer`), skipping files already in the library; optional delete-from-source only after a full SHA-256 match.
- Projects: Siril processing projects are built as local folders symlinked back to NAS-resident frames (not copies), then handed to Siril via CLI (`internal/siril`) for stacking/processing. Listing a project (`projectfs.ListFrames`) reads the links only and never touches the NAS (a check per frame took minutes when it was busy); code that needs a file to exist checks it itself.
- FITS files are parsed and rendered as autostretched preview PNGs (`internal/fits`); users can inspect and delete bad frames directly against the NAS/project.

### Persistence & environment overrides

- SQLite prefs/catalog DB defaults to the platform config dir (`~/.config/eirin/prefs.db` on Linux, etc.) — overridable via `EIRIN_DB_PATH`.
- Automatic backups (desktop, `internal/app/backup.go`, rotation in `internal/store/backup_rotate.go`): every 30 min, if the DB changed, a copy goes to `prefs_<timestamp>.db` next to the DB; those older than 48 h are deleted (age = the timestamp in the name), except the newest. Settings → Application's "Back up now" writes `prefs_manual_<timestamp>.db`, which is never deleted.
- Wails' local webserver port is overridable via `EIRIN_PORT`.
- Tests must never touch the real user DB: every package with DB-dependent tests sets `EIRIN_DB_PATH` to a temp path in its `TestMain` (`main_test.go`).

### Testing conventions

- Tests are whitebox (same package as the code under test), one `_test.go` file per source file.
- `newTestStore(t)` / `newTestApp(t)` helpers (in each package's `main_test.go`) build isolated store/app instances backed by a `t.TempDir()` SQLite file — never in-memory, never the real DB.

### Stacking (projects and per-night stacking)

Eirin stacks Seestar (S30/S30 Pro/S50/S50 Pro) subs itself, by running Siril scripts headless (`siril -s script.ssf`; success = the "Script execution finished successfully" log line, not the exit code). The pipeline lives in `internal/stacking` (pure Go behind a `Runner` interface, so tests use a fake runner); `internal/app/stacking*.go` is the Wails layer (`_desktop.go`/`_server.go` split) running one job at a time and emitting `stacking:progress`. Work happens in `<project>/.eirin/` (log: `.eirin/stack.log`); library files are only ever read through symlinks.

- Chain: `link` → `calibrate -cfa -equalize_cfa -debayer` → optional background extraction (`seqsubsky`, or GraXpert) → `seqplatesolve` (falls back to `register -2pass`) → `seqapplyreg -framing=max|current` with frame filters → `stack … rej 3 3 -norm=addscale -weight=…`. Background extraction has two methods (`Options.BackgroundMethod`, a toggle in the form): `siril` (`seqsubsky`, writes `bkg_<seq>`) and `graxpert` (`stacking/graxpert.go`, behind the `BackgroundExtractor` interface so tests use a fake; the real `GraXpertRunner` runs `graxpert -cli -cmd background-extraction -correction Subtraction -smoothing S -output <stem> <file>` on the CPU). GraXpert runs once per frame, `GraXpertPasses` times (default 2, each pass on the previous result, smoothing default 0.7), and each result replaces the frame under its own name — so the sequence keeps its name and later steps are unchanged; any failing frame fails the step. It applies to the lights and also to each stack when merging (never to per-night stacks). The executable comes from the `graxpert_path` pref (Settings → Programs) or PATH (`internal/graxpert`); `App.requireGraXpert` refuses to start a stack without it. Note `link` writes no `.seq`: the next sequence command (e.g. `calibrate`) creates it, so check for the linked files instead.
- Projects have a `kind` (`projects.kind`): `standard` (Stack… button; result saved in the project root, optionally a `_spcc` copy; existing stacks in `stacks/` are merged in) or `nightly` (per-night stacking: lights are filed into `nights/<session key>/lights`, session = local noon-to-noon night × object × scope × filter; each night is stacked, copied to a library folder (default `<root>/individual_stacks`), indexed as a `stacked` frame and recorded in `session_stacks`; optionally its subs are deleted, tombstoned in `deleted_subs` so import skips them).
- Weighting of night stacks: every stack carries `STACKCNT` (Siril) plus Eirin's `EIRINSTK`/`EIRINNGT` keywords; merging stacks uses `-weight=nbstack`, which weights each by its `STACKCNT` (and the merged result's `STACKCNT` is the sum, so merges chain). Merge inputs are copied locally first because plate solving writes WCS into headers.
- Saving a project's outputs to the library (`ImportOutputFiles`) marks the copied files public only if they are indexed as `processed` (a FITS named PROCESSED/FINAL/HERO; never stacks, and rasters are always `image`). In a project, every frame list (lights etc.) starts collapsed; only the outputs are open.
- Native engine (`Options.Engine = "native"`, the form's "Eirin (GPU)"): `eirin-stack`, our own Rust/wgpu stacker in `stacker/` (**GPL-3.0-or-later**, started from darkroom, maintained here; Eirin stays MIT by only exec'ing it — never copy code from `stacker/` into Go). Contract: Eirin writes `job.json` (`internal/nativestack/spec.go` ↔ `stacker/src/job.rs`, versioned, unknown fields refused) and reads JSON-lines events from stdout (non-JSON lines skipped: drivers print there). One job does analyze → register → stack → crop → BGE (GraXpert's model, once on the stack, `bgeSmoothing`) → SPCC, weighting by noise (Siril's 1/σ², FnNoise1 on the CFA) by default, writing STACKCNT/LIVETIME/keywords itself (no Siril). Framing: `min` (common area), `mosaic` (plate-solved canvas, cropped), auto = mosaic when the lights' pointings spread (p95) over ¼ of the field (`stacking.DetectMosaic`, same rule in `stacker/src/mosaic.rs`); per-night stacks use `max`. `internal/app/stacking_native_desktop.go`: outputs go to `.eirin/native_*.fit`, then are moved to the usual names (`_bge`, `_spcc`). Merging with `stacks/` is still Siril's (native stacks the lights, Siril merges). BGE runs on the CPU with ONNX Runtime linked statically (one 256×256 inference, ~0.1 s; GPU providers were slower and needed an installed ONNX Runtime, so they were removed: don't add them back, nor any ONNX Runtime setting). Eirin finds the binary via pref `native_stacker_path`, else next to its own executable, else PATH; `just dev` symlinks it into `bin/` and `just build` copies it there (`just stacker-into-bin`, skipped without cargo). Releases ship it in all three packages (`release.yml`: next to `eirin` in the zip and AppImage, `/usr/bin` in the .deb, plus its GPL licence text); the zip updater replaces `eirin-stack` too when the archive has one (`updater.installZip`). Settings → Programs shows `eirin-stack doctor`. `just build-stacker`, `just test-stacker`, `just test-stacker-e2e <lights>`.
- Form values are remembered per project (`projects.stack_options`, JSON of `stacking.Options`). A project never stacked starts from `stacking.DefaultOptions`: the native engine (Siril when eirin-stack isn't found, `GetStackingOptions`) and filters roundness 98, wFWHM / background / stars 99.
- Frame-filter graphs (`components/projects/FrameFilters.svelte`): per filter, a curve of the frames from best to worst over a 0–100% axis (`FilterCurve.svelte`; better is always up; one line per night in a nightly project), so the cut sits at the typed percentage; from `eirin-stack measure` (`stacker/src/measure.rs` ↔ `nativestack.Measure`), which runs the stack's own pass 1 so the frames shown as left out are the ones the native engine drops. `App.MeasureFrames` (`internal/app/framestats.go`) measures the lights not yet in the `sub_metrics` table when the form opens (~20/s from a NAS), emits `framestats:progress`, and stops when the form closes; nothing in the form waits for it, nor for `GetStackPlan`. Don't use the frames' Siril metrics there: roundness was never stored, many old backgrounds are 0, and Siril measures differently. The cut rules live in `lib/projects/frameStats.ts` and must match `register.rs` (`compute_wfwhm`, `quality_cuts`).
- The running stack is shown from any tab: `StackingStatus` carries `projectId`/`projectName`, the header's `StackingIndicator.svelte` pill opens the project (App calls `ensureStackingListener` at startup), and the Projects sidebar marks it.
- Frame check (`internal/framecheck`, pure; `internal/app/projectcheck*.go`): when lights are added to a project (`AddFramesToProjectDetailed` → `autoCheckProject`, desktop only, enabled in `startup_desktop.go`), its lights that have no Siril metrics yet are analyzed (the Library's `analyzeFrame`), one project at a time in a queue that pauses while a stack runs; progress is `projectcheck:progress`. `GetProjectCheck` compares each light with its night (session × exposure; the project at that scope/filter/exposure if the night has < 5 frames) using median + MAD, and lists the ones that look bad with plain-language reasons. Thresholds were tuned on the user's ~51k real subs (≈2.7% flagged; the heavy nights were real clouds). `components/projects/ProjectCheck.svelte` is the banner; Review opens `BlinkModal` with `notes`: Reject = reject in the library and remove from the project (Restore undoes both), Keep = stop suggesting it in this project (`project_kept_frames`).
- Stack queue (Projects sidebar → "Stack queue", `components/projects/StackQueue.svelte`): entries are object × telescope × filter (as per-night sessions group them) with non-rejected lights from at least N nights in the last W days (`internal/stackqueue`, pure; `internal/app/stackqueue.go`). Names of one scope × filter shot at the same spot are one entry (`stackqueue/nearby.go`: centres within `NearbyFraction` = ⅓ of the scope's field short side, anchored on the name with most subs; positions are the subs' RA/Dec, else `objectEstimator`; the catalog has no Caldwell names, so "C 63" vs "NGC 7293" relies on positions), so their nights count together; the `separateNames` setting turns it off. Done marks and last projects stay per name (`stack_queue` rows): marking an entry marks all its names with one timestamp, and the Done list regroups rows by that timestamp. The user ticks entries and Eirin creates one new project each (kind chosen in the queue) with the subs symlinked; creating never removes an entry. "Done" is manual only, per entry: it hides the entry for X days, and afterwards only nights after the mark count. Deleting a project offers to mark its entry done (`ProjectStackQueueEntry`: the entry it was last created from, if still in the queue). Per-entry state (done mark, last project) is in `stack_queue`; settings (N, W, X, kind) in the `stack_queue` pref as JSON.

### Sub positions and background analysis

- Every light gets a position at index/import time from its header (`headerPosition` in `internal/app/indexer.go`): a Seestar writes the pointing as `RA`/`DEC` in **JNow** without an `EQUINOX` card and without a WCS, about 0.34° off J2000 in 2026, so such pointings are precessed to J2000 (`catalog.PrecessToJ2000`, Meeus ch. 21; residual vs plate solves ≈0.02–0.06°). Headers with an `EQUINOX` (Siril writes 2000) are taken as is. A bare pointing has no pixel scale, so it never draws a footprint (Atlas, processed outlines need one). Frames indexed before this were backfilled once per root (`backfillPointing`, pref `pointing_backfilled` = root).
- Background analysis (desktop, `internal/app/autoanalyze*.go`, Settings → Library, pref `auto_analyze`, on by default): a worker analyzes the library's non-rejected light/stacked/processed FITS frames that have no Siril metrics (`store.GetFramesToAnalyze`, newest first), one at a time, Siril reniced (`siril.WithLowPriority`), waiting while a stack, a project's frame check, the Library's own analysis or indexing runs. It runs 30 s after startup, when indexing or an import adds frames (`autoAnalysis.wake()`), and every 30 min; frames that fail are skipped until restart. Progress is `autoanalysis:progress`; the header shows `AnalysisIndicator.svelte` while it works.

### Headless/server mode: the public gallery

`just build-server` builds a `-tags server` binary for headless Docker deployment: a **public photo gallery** (grid + lightbox, Sky Atlas, Slideshow) of the final images (processed/image types) that the user marked **public** (`frames.public`, set from the Library with `App.SetFilesPublic`: Public button, `p`, context menu; the desktop Sky Atlas, `App.GetAtlasIndex`, shows only public images too). It is a different program from the desktop app, not the app in read-only mode:

- `main_server.go` binds only `app.Gallery` (`internal/app/gallery_server.go`) to Wails, never `*App`, so no library RPC exists on the server; `main_desktop.go` binds `*App`. `Gallery.ServiceStartup/Shutdown` run `App`'s lifecycle. The side-channel REST API and `/eirin/raw` are off in the server build.
- Visitors address pictures by opaque ids (`gallery.PublicPath`: `/g/<sha256 prefix>.<ext>`), never by path or file name. `GalleryInfo` carries only title/texts and, per picture, an id, title, and details parsed server-side from the file name (`gallery.Describe`, a port of `lib/slideshow/frameInfo.ts`). `servePreview` resolves ids with `a.publicToReal` and refuses anything else. Never return a path, file name or non-final frame from `Gallery`.
- Config (`gallery.Load`): `EIRIN_GALLERY_*` env vars over an optional JSON file (`/data/gallery.json` or `EIRIN_GALLERY_CONFIG`): title, subtitle, about, theme, default view, home link. No settings UI.
- The frontend is its own bundle: entry `frontend/gallery/`, app in `frontend/src/gallery/`, built by `vite.gallery.config.ts` into `frontend/dist-gallery` (embedded only by the server build; the desktop embeds `frontend/dist`). It reuses `SkyAtlas.svelte` and `SlideshowView.svelte` with a `gallery` prop (no file names, no desktop actions). Their `$app` imports are aliased to `src/gallery/appShim.ts`, which answers the same calls from `Gallery` (called by name, `Call.ByName`: there are no generated bindings for it) — anything the shared code imports from `$app` must exist there. Routing is by URL hash (`#/atlas`, `#/slideshow`, `#/image/<id>`).
- Pictures (`internal/linkedimg`, `internal/app/pictures.go`): a finished picture is up to two files, its processed FITS ("HQ", full dynamic range, heavy) and its PNG/JPEG/TIFF export; either may be missing. `linkedimg.Build` pairs them: manual links first (`image_links` table, raster path → FITS path, `store.NoProc` = "never pair by name"; set with `LinkImages`/`UnlinkImages`, followed on rename and root rewrite), then same folder + same stem (`indexer.FITSTwins`); a second export of an already paired FITS is dropped. The primary file (the FITS, else the export) describes the picture and is its key/id. `SetFilesPublic` marks both files (`withPartners`) and `syncPublicPairs` (also after each index) makes a late export of a public FITS public, since the snapshot only keeps `public=1` files. `LibraryFrame.ImgPath/HQPath` carry the pair (Library rows, `GetPictures` for the Slideshow, `AtlasIndexEntry` for the Atlas: one entry per public picture, WCS from the primary, `NasPath` = primary). The gallery's `GalleryImage` has `path` (the picture's id) plus `imgPath`/`hqPath` ids, one entry per picture; `buildGallery` pairs only public frames. There is no format setting or switch any more: the viewers show the export by default and `ui.highQuality` (HQ button / `Q`, persisted in `ui_state`, so also in the gallery's localStorage) shows the FITS; `lib/pictures.ts` `pictureFile` picks the file and returns a warning when HQ is wanted but missing (a picture with only a FITS is just shown). The Atlas `PreviewCache` swaps a bitmap to the other file once it has loaded.

`just docker-build` builds the image via the root `Dockerfile` (multi-stage: `npm run build:gallery` → Go backend build with `CGO_ENABLED=0` → minimal `alpine` runtime; the binary is fully static since `modernc.org/sqlite` is pure Go).

The server never shares the desktop's database. The desktop's `snapshot.Publisher` (enabled by the `snapshot_enabled` pref, Settings → Sharing) writes a `VACUUM INTO` copy to `<root>/.eirin/library.db` after changes and on shutdown. The server's `snapshot.Loader` polls it, copies it to `EIRIN_DB_PATH`, rewrites `nas_path` prefixes to `EIRIN_ROOT` (required env var), prunes it to non-rejected final images marked public (`PruneToFinals`; `buildGallery` checks the flag again), and swaps it in read-only (`App.db` is an `atomic.Pointer`; always use `a.store()`), emitting `library:updated`. Startup is split in `startup_desktop.go`/`startup_server.go`.

As defence in depth (`*App` isn't even bound in server builds): every `App` method that writes to the DB or the filesystem starts with `a.requireWritable()` (returns `errReadOnly` in server builds), and path-taking reads (previews, headers, raster images, atlas sizes, `/api/image`, directory listings) call `a.checkServable(path)`, which only allows paths in the viewer's `frames` table. Add both guards to any new method of those kinds. Tests of write methods call `skipInServer(t)`. Methods that can't work headlessly at all (Siril, Seestar import, reveal in file manager) are still split into `_desktop.go`/`_server.go` pairs gated by `//go:build !server` / `//go:build server`.

`internal/app/capabilities.go` exposes `AppInfo.Capabilities.DesktopMode` and `.ReadOnly` to the desktop frontend (always desktop/writable there now, since the server serves the gallery bundle instead). In the gallery `lib/prefs.ts` keeps preferences in the browser's `localStorage` instead of `SetPref`; always persist prefs through `savePref`. (`PreviewPane`'s `serverRendered` option, from the old read-only Library viewer, is currently unused.)

### Display images (Sky Atlas, Slideshow, public gallery)

Anything shown as a finished picture goes through `internal/previews`, served as plain JPEGs on `GET /eirin/preview?path=&size=&stretch=` (`app.PreviewRoute`). That route is mounted on Wails' own asset server via `app.AssetMiddleware` (`AssetOptions.Middleware` in `main.go`), so it is same-origin in both builds and images never travel as base64 inside RPC replies. Don't add RPC methods that return image data; use this route. Each file version is rendered once at native size (capped at `fits.MaxRenderSize`) and shrunk into a pyramid of levels (`previews.Levels`: 512/1024/2048/4096, plus native), cached on disk (`EIRIN_CACHE_DIR`, `EIRIN_PREVIEW_CACHE_MB`) and in a memory LRU. Concurrent requests share one render, and renders are bounded (`renderSlots`). Responses carry an ETag and `no-cache`, so browsers revalidate cheaply (304). The frontend (`lib/images.ts`) asks for the level matching the on-screen size × devicePixelRatio and asks again as the user zooms: the Atlas per overlaid footprint (`lib/atlas/previews.ts`), the Slideshow per area size, and `PreviewPane` per zoom. The server pre-renders the gallery's pictures after each snapshot (`warmPreviews`, `EIRIN_PREVIEW_WARM=0` to disable), stopping at 80% of the cache budget. The desktop Library's FITS preview stretches pixels itself (adjustable stretch, histogram, WebGL): it fetches them from `GET /eirin/raw?path=&size=` (`app.RawPreviewRoute`, `fits.EncodeRawPreview`: a JSON header including the FITS header, then uint16 samples), not an RPC; `lib/library/previewCache.ts` aborts loads for rows the user moved past, and the backend drops requests whose client went away while waiting for a render slot. Blink still uses `GeneratePreview`.

The Sky Atlas is the landing view. Once it has loaded and painted (`onready`), App mounts the Library hidden so it loads in the background, then (desktop) Coverage once the Library has loaded (`onloaded`) — see "Background preloading" in `App.svelte`. Views mounted while hidden must cope with a 0×0 size and `active=false` until shown.

`fits.ReadFITSHeader` reads only the header blocks (fitsio's own `Open` reads every HDU's data), and pixels are streamed straight into float32 (`fits/reader.go`). Keep header-only callers off any path that loads pixels.

The server build has one HTTP listener: Wails' own server (the gallery frontend + RPC/WebSocket events, via `WAILS_SERVER_HOST`/`WAILS_SERVER_PORT`). Eirin's side-channel REST API (`internal/server`, `/api/status` `/api/frames` `/api/image`, via `EIRIN_PORT`) is desktop-only — don't conflate the two when changing ports.

Sky guides (Atlas and gallery): the "Constellations" and "Milky Way" toggles (`ui.atlasConstellations`/`ui.atlasMilkyWay`, both on by default) draw right over the background, so pictures cover them (`lib/atlas/guides.ts`: canvas and lazy loading; pure and Vitest-tested `constellations.ts`, `milkyWay.ts`). They use the Universe view's sky data. The band is `milkyway.png` resampled once into a cube map and painted coarsely per view, not polygons, so nothing needs clipping; it fades out in fields under ~15°. Constellation names go last (`quiet` labels): they never cover a picture or another label, and the Labels toggle hides them.

### Universe view (3-D)

The Universe tab (after the Sky Atlas; also in the gallery as `#/universe`) shows the public pictures in 3-D: inside the sky at the Sun, then a globe, then every target at its true distance (Milky Way, Local Group, deep sky). Plan and design notes: `docs/plans/universe-3d.md`. It is modelled on PhotonLog's Universe view, which is GPL-3.0: **never copy its code or shaders**; data comes only from original sources (d3-celestial, BSD-3; SIMBAD/literature).

- Backend: `App.GetUniverse` (`internal/app/universe.go`) groups public pictures into targets with `internal/universe` (match by catalog name, else nearest catalog DSO within 0.5° of the picture's position, else by object name) and adds integration hours/nights from the lights. Distances come from the catalog's `dist_ly`/`kind` columns (`internal/catalog/data/catalog.tsv`, regenerated by `go run ./scripts/catalog-distances`, hand fixes in its override maps) or the user's override (`object_distances` table, `SetObjectDistance`, keyed `cat:<name>` or the normalised object name; the snapshot drops name-keyed rows whose frames were pruned). The gallery's `Gallery.GetUniverse` uses opaque ids and no names or hours.
- Frontend: `components/UniverseView.svelte` (+ `components/universe/`) over `lib/universe/`: `renderer.ts` (three.js, imported lazily, renders on demand), `layers/` (stars, globe, disc, shells, structure, target lines), `overlay.ts` (HTML rings, photos via `/eirin/preview`, labels, edge chips), `components/universe/PictureViewer.svelte` (a target's pictures full size over the view: click the selected target's picture, the panel's thumbnail/View, or Enter), and pure, Vitest-tested `zoom.ts`, `coords.ts`, `sizing.ts` (`npm test`). Sky data (`lib/universe/data/`: stars, constellations, Milky Way; shared with the Sky Atlas) is generated by `go run ./scripts/universe-sky` from a pinned d3-celestial commit.

### Updates

Settings → Application (desktop only, `components/settings/UpdatesRow.svelte`) checks `releases/latest` on GitHub **only when the user clicks "Check for updates"** — never at startup or in the background. `internal/updater` is pure Go; `internal/app/updates_desktop.go` is the thin Wails layer (`CheckForUpdate`, `InstallUpdate`, `RestartApp`, `OpenReleasePage`; `_server.go` stubs). The running version is `updater.Current`, injected via `-ldflags -X` from the `EIRIN_VERSION` env var in `build/linux/Taskfile.yml` (`release.yml` sets it to the tag; anything else is `"dev"` and is never updated). How it installs depends on `updater.Detect()`: AppImage (`$APPIMAGE`) and bare binary (zip) are replaced atomically in place; a `.deb` (exe under `/usr/`, not `/usr/local/`) is downloaded and installed through `pkexec` (polkit password dialog, since a GUI has no tty for sudo; `internal/updater/deb.go`): with `dpkg -i` when an unprivileged `apt-get install -s` says only Eirin would change, else with `apt-get install`. Don't go back to apt for everything: it runs the system's apt hooks, and PikaOS's `pika-undo` copies the whole system before each install (minutes, looked like a hang). The installer's output goes to a file, not a pipe, so closing Eirin doesn't break it. Every download is verified against the release's `SHA256SUMS` (written by the `release` job) and refused without one. Release asset names (`eirin-linux-amd64.{AppImage,deb,zip}`) are what the updater looks for — keep them in sync with `release.yml`.

### MCP server (coding agents)

The desktop app serves MCP (official Go SDK, streamable HTTP, stateless) on `127.0.0.1:7071/mcp` (`EIRIN_MCP_PORT`) so coding agents can work with the running app; off until turned on in Settings → Agents (`AgentsTab.svelte`), which also sets it up in Claude Code (`claude mcp add`, found on PATH, in its usual folders or in the VS Code extension) and shows the config for others. `internal/mcpserver` has everything that doesn't need the app; the tools are in `internal/app/mcp_library_desktop.go` and `mcp_projects_desktop.go`, thin wrappers over the App methods.

- Settings and token are in `mcp.json` (0600) next to the DB, **never in the DB**: the snapshot copies it to the NAS. Every request needs the token; browsers are refused.
- Access is `read` (default), `write` or `delete`; a tool above the level isn't listed at all. Register reading tools with `mcpTool` and changing ones with `mcpChange` (checks `requireWritable`, logs, and tells the open views through `library:updated` / `projects:updated`, gathered for 0.7 s).
- Agents name projects by id and frames by library path (`mcpSelect` refuses any path without a record under the root), or a filter plus `expectedCount`. Keep it so: never pass an agent's path to an App method unchecked, nor return header fields such as the site's coordinates.
- Deleting is two steps and a dry run by default: `delete_rejected_frames` takes rejected frames only; `delete_stacked_subs` (the subs of a nightly project's stacked nights) refuses a night whose stack is unreadable or holds under 95% of its subs, subs added after stacking, and subs another project links. Night stacks of the native engine star-match every sub to one reference, so mosaic nights lose subs: that check is what protects them.

### Settings view

`components/SettingsView.svelte` is a tab list (Library, Programs, Sharing, Agents, Application; `lib/shell/settingsNav.svelte.ts` holds the open one, so other views can point at a tab) over panels that all stay mounted. Each setting is one `SettingRow` (label, at most one short hint, controls on the right, optional details below) inside a `SettingGroup`; external programs use `ProgramRow`. Keep explanations out of it: a hint (shown behind an (i)) only when the label isn't enough, the rest in a tooltip or a `<details>`.

### Text in the UI

Never put explanations on the page. What an option does goes behind an (i) (`components/InfoTip.svelte`, hover or focus), and only when the label isn't enough; if the control makes it obvious, write nothing. Only state, results, warnings, errors and what a delete removes are always visible, in one short sentence.

### Landing page

`landingpage/` is a separate, fully static [Astro](https://astro.build) site (its own `package.json`, not part of the Wails build), served by nginx from a Docker image (`landingpage/Dockerfile`, built from the repo root, port 8080) that `.github/workflows/landingpage.yml` pushes to `ghcr.io/hawawa4/eirin-landingpage` on pushes to `main`; the owner hosts it at https://eirin.hawawa.org. Screenshots are imported straight from `../docs/img/`, shared with the README, so retaking a screenshot there updates both. Short `.webm` clips in `../docs/vid/` (imported with `?url`) are shown by `Media.astro`: the screenshot is the poster, and the clip only loads and plays once scrolled into view (never autoplays under `prefers-reduced-motion`). `site`/`base` in `astro.config.mjs` default to `https://eirin.hawawa.org` + `/` and can be overridden with `SITE_URL`/`BASE_PATH` (also Docker build args). Keep the copy plain and factual; no AI-generated images.

### Siril scripts (`siril/`)

Standalone Python scripts that run inside Siril 1.4+ (sirilpy), not part of the Go/Wails build: the app neither imports nor runs them. One folder per script, each with its own README, CHANGELOG, LICENSE and release zip; `siril/README.md` is the index. Today: `siril/stack/` (EirinStack, below), `siril/bge/` (EirinBGE, below) and `siril/sharpstar/` (EirinSharpStar, AI star sharpening: a PyTorch U-Net trained on synthetic star fields, with an inference pipeline in `eirinsharpstar/core.py` inlined into the Siril script by `tools/build_plugin.py`). **Before working on it, read `siril/sharpstar/docs/DEVELOPMENT.md`** (data, checkpoints, model lineage, lessons, plan); `docs/DESIGN.md` and `docs/sirilpy_notes.md` cover the design and Siril's Python API.

- Run everything from the script's folder through its `./py` wrapper (the shared `siril/.venv`, which sees Siril's own Python packages read-only through a `.pth`); `just sharpstar-test` / `just sharpstar-release <version>` wrap the common steps.
- Large local data stays out of git (`siril/sharpstar/.gitignore`): `data_cache/` (bench crops, cached outputs, PSF bank), `runs/` (checkpoints; `runs/v4ft/ship.pt` is the shipped model), `example/`, `dist/`. Never commit model weights; they ship only in the release zip.
- Releases: tag `sharpstar-v<version>`, created with `gh release create ... --latest=false` (command in `tools/make_release.py`). The app's updater reads `releases/latest`, so a script release must never be marked latest; the prefixed tag also keeps `release.yml` and `tag.yml` from treating it as an app version.
- The script must keep working in a fresh Siril: only numpy, scipy, PyQt6 (from Siril) and PyTorch or ONNX Runtime (it installs `onnxruntime` itself when neither is there). Never put `%` in an `undo_save_state` label: Siril uses it as a printf format and crashes.
- Licence: MIT like the app, except `siril/sharpstar/baselines/graxpert_deconv.py` (GPL-3.0 port of GraXpert, benchmark only; never import it from the script).
- `siril/bge/` (EirinBGE): AI background extraction for linear images, imported from the author's private hawabge repo (the local archive: history, panels, training data). **Read `siril/bge/docs/DEVELOPMENT.md` first.** The pipeline in `eirinbge/` and the network in `train/model.py` are inlined into `plugin/EirinBGE.tmpl.py` by `tools/build_plugin.py` (one shared namespace) → `dist/EirinBGE/`. `just bge-test` / `just bge-release <version>`; release tag `bge-v<version>`, `--latest=false`. Local only, never committed: `runs/a9/ck_16000.pt` (the shipped model), `data_cache/`, `dist/`. MIT: the GraXpert options run the user's own copy of GraXpert's AI model (CC BY-NC-SA 4.0, never shipped) through `eirinbge/graxpert_model.py`, written from an interface description; `baselines/graxpert_bge.py` (GPL-3.0 port) is for benchmarks, data generation and tests only, never imported by the script or copied from, and nothing GPL goes into the zip.
- `siril/stack/` (EirinStack): stacks a Siril working folder (`lights/ darks/ flats/ biases/`) with eirin-stack. Siril makes the masters (its OSC-script commands, in `masters/`, reused while no frame changed; a folder with one file = a master), eirin-stack does the lights via the same job spec as Eirin (`eirinstack/stacker.py` ↔ `stacker/src/job.rs`: change both together). Logic in the `eirinstack/` package (Siril's menu ignores subfolders), entry `EirinStack.py`, MIT; the release zip bundles the Linux eirin-stack under `bin/<platform>/` with its GPL text (`just stack-script-test`; release = bump `VERSION` + CHANGELOG, push main, `just stack-script-release <version>` pushes tag `stack-v<version>` and `.github/workflows/siril-stack.yml` builds on ubuntu-22.04 and publishes with `--latest=false`; never release a locally built zip: its eirin-stack needs the local glibc, 2.44 on the dev machine). OSC FITS only: eirin-stack reads pixels and `BAYERPAT` in file order, so lights tagged `ROWORDER = 'BOTTOM-UP'` (Siril-converted raws) are refused, and a master whose ROWORDER differs from the lights' gets a row-flipped copy (Siril itself keeps file order and the tag, checked with Siril 1.4.4).

### Linux note

Wails requires `libwebkit2gtk-4.1-dev` (not the older 4.0 variant) on Ubuntu 22.04+/derivatives. Wails v3 defaults to GTK4/webkitgtk-6.0 on Linux and calls GTK3 legacy, to be removed in a later 3.x (still there in 3.2); this project targets the GTK3/webkit2gtk-4.1 stack instead, so `build/linux/Taskfile.yml` passes `-tags gtk3` to `go build` (and `wails3 generate bindings`). The `wails3` CLI itself must also be installed with `-tags gtk3` (`go install -tags gtk3 github.com/wailsapp/wails/v3/cmd/wails3@...`), or its own cgo-linked internals will probe for GTK4/webkitgtk-6.0 instead.
