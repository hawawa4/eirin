# Eirin

[![CI](https://img.shields.io/github/actions/workflow/status/hawawa4/eirin/ci.yml?branch=main&label=CI)](https://github.com/hawawa4/eirin/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/hawawa4/eirin)](https://github.com/hawawa4/eirin/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE.md)

Eirin is a desktop app for managing astrophotography data. It keeps your subs, calibration frames and finished images in one folder (ideally on a NAS), lets you preview and cull FITS frames, and stacks them, either with its own GPU stacker or with [Siril](https://siril.org). Processing after that is up to you.

It was built around the Seestar S30 Pro and S50 Pro, so that's the workflow it fits best. Other cameras may work, but they haven't been tested much.

Website, with more screenshots and short clips: <https://eirin.hawawa.org>

![Eirin's Library view, with frames grouped by target](docs/img/libraryview.png)

## Contents

- [What it does](#what-it-does)
- [Install](#install)
- [Getting started](#getting-started)
- [Coding agents](#coding-agents)
- [Headless server](#headless-server)
- [Siril scripts](#siril-scripts)
- [Configuration](#configuration)
- [Development](#development)
- [Similar software](#similar-software)
- [License](#license)

## What it does

You pick a root folder. Eirin reads the FITS headers into a local SQLite database and leaves the files where they are. Everything else works from that index.

| View | What it's for |
|------|---------------|
| **Sky Atlas** | Your plate-solved public images (the ones you marked ★ Public in the Library) drawn where they really are on a chart of the sky. Useful for seeing what you've covered and where the gaps are. |
| **Universe** | The same images in 3-D, with every target at its true distance. |
| **Slideshow** | Your finished images, full screen. |
| **Import** | Copies files from a Seestar into the library. It shows what will be copied and where before it does anything, and skips files the library already has. It can delete from the device afterwards, but only once a full SHA-256 of the copy matches the original. |
| **Library** | Every frame under the root, grouped by object, date, filter or type, with filters and search. Preview frames, blink through a set, reject frames (hidden, not deleted) or delete them for good. |
| **Projects** | A project is a local folder in the layout Siril expects, with the frames symlinked from the library (or copied, if you prefer). Stack it in Eirin, all at once or night by night, or open it in Siril, then save the results to the library. The stack queue lists targets shot on several recent nights that are ready for a project. |
| **Coverage** | Light frames grouped by framing and telescope, drawn as outlines on the sky. Good for finding data of the same target filed under different names, or the panels of a mosaic, and turning a selection into a project. |
| **Storage** | A treemap of disk usage per target, broken down by night and frame type. |

With Siril installed, Eirin also measures star FWHM and plate-solves frames in the background, and points out the frames in a project that look worse than the rest of their night.

![Sky Atlas with processed images placed near the Leo Triplet](docs/img/skyatlasview.png)

## Install

### Linux

Download the latest build from the [Releases page](https://github.com/hawawa4/eirin/releases):

- **`.deb`** (Debian, Ubuntu and derivatives): `sudo apt install ./eirin-linux-amd64.deb`
- **`.AppImage`**: `chmod +x eirin-linux-amd64.AppImage && ./eirin-linux-amd64.AppImage`
- **`.zip`**: extract it and run the `eirin` binary (keep `eirin-stack` next to it)

All three need `libwebkit2gtk-4.1-0` (the `.deb` pulls it in for you). Eirin checks GitHub for a new version when it starts, and installs it if you say so.

### Windows and macOS

No packages are published yet. The app builds on both with `wails3`, but that isn't tested in CI. See [Development](#development).

### Other programs

- **eirin-stack**, Eirin's own stacker, is included in the packages. It stacks on the GPU, then can remove the background and colour-calibrate the result (SPCC). It's the default in a project's Stack form. More in [stacker/README.md](stacker/README.md).
- **[Siril](https://siril.org)** is optional. It's needed for plate-solving, FWHM analysis, opening projects in it, and stacking with it instead of eirin-stack.
- **[GraXpert](https://graxpert.com)** is optional too, as another way to remove the background when stacking with Siril.

Eirin finds them by itself if they're on your `PATH`; otherwise set their location in Settings → Programs.

## Getting started

1. **Choose a root folder** in Settings. Subs, calibration frames, stacks and final images all live here. A NAS share works well. Choose a local projects folder too.
2. **Import** from the Seestar. The device shares its storage over SMB, so mount it and pick the mount point as the source (see below).
3. **Go through the frames** in the Library and reject the bad ones.
4. **Create a project** from the selected or filtered frames, and stack it in Eirin or in Siril.
5. **Process the stack** in whatever you like, and save the results to the library. Once they're plate-solved and marked ★ Public in the Library, they appear on the Sky Atlas.

<details>
<summary>Mounting the Seestar on Linux</summary>

Mount the share (needs `cifs-utils`) and pick that folder as the import source:

```sh
mkdir -p ~/mnt/seestar
sudo mount -t cifs -o guest,uid=$(id -u) "//seestar.local/EMMC Images/" ~/mnt/seestar
```

Unmount when you're done:

```sh
sudo umount ~/mnt/seestar
```

If `seestar.local` doesn't resolve, use the Seestar's IP address instead.

</details>

## Coding agents

Eirin has an [MCP](https://modelcontextprotocol.io) server, so an agent such as Claude Code can answer questions about your library and do things in it: find targets worth a project, create projects from the stack queue, stack them, reject frames, mark pictures public, or clear out old subs.

Turn it on in **Settings → Agents** and choose what agents may do: look only (the default), make changes, or also delete. **Set up** adds it to Claude Code; for Codex, Gemini CLI, Cursor and others, copy the configuration shown there. It works while Eirin is open, only on the same computer, and only with the token in that configuration.

To free disk space, ask your agent to "clear old subs". It follows Eirin's own procedure: it stacks the old subs of each target, shows you the stacks, and deletes the subs only once you confirm.

## Headless server

A public photo gallery for your finished images, for running on another machine such as the one next to your NAS: a grid of pictures with a full-size viewer, the Sky Atlas, the Universe view and a Slideshow. It's not the app with parts removed: the server build has no Library, no Settings and no way to change anything. Visitors only ever see the final images you marked as public, under opaque ids: no folder or file names, and no raw or calibration frames. There's no login or TLS, so put it behind your own reverse proxy if you expose it.

It never shares the desktop's database. The desktop app publishes a snapshot, and the server loads it:

1. In the desktop app, choose what to show: in the Library, select your processed images and click **★ Public** (or press `p`, or right-click → Show in public gallery). Nothing is public until you mark it, and the **Public** chip next to the type chips filters to what is. Then turn on **Settings → Sharing → Publish for the server**. It writes a copy of the library database to `<library>/.eirin/library.db` shortly after changes and when the app closes.
2. Run the server with the library mounted. Images are published to `ghcr.io/hawawa4/eirin-server` on tagged releases:

   ```yaml
   services:
     eirin-server:
       image: ghcr.io/hawawa4/eirin-server:latest
       restart: unless-stopped
       ports:
         - "8080:8080"
       volumes:
         - /mnt/nas/Astro:/library:ro   # your library; the path doesn't need to match the desktop's
         - ./eirin-data:/data           # the server's local copy of the snapshot, preview cache and gallery.json
       environment:
         EIRIN_GALLERY_TITLE: "My night sky"
         EIRIN_GALLERY_SUBTITLE: "Seestar S50 astrophotography"
         EIRIN_GALLERY_HOME_URL: "https://eirin.example.org"
   ```

3. Open `http://<server>:8080`. The server checks for a new snapshot every minute, copies it, rewrites the file paths to where the library is mounted on the server, keeps only the images marked public, and swaps it in. Open browser tabs refresh by themselves.

The gallery is configured by environment variables, by a JSON file, or both (the variables win). The file is `/data/gallery.json`, or wherever `EIRIN_GALLERY_CONFIG` points; editing it needs a restart.

| Variable | JSON key | Default | Purpose |
|----------|----------|---------|---------|
| `EIRIN_GALLERY_TITLE` | `title` | `Astrophotography` | Name in the header and the page title |
| `EIRIN_GALLERY_SUBTITLE` | `subtitle` | none | A line under the title on the front page |
| `EIRIN_GALLERY_ABOUT` | `about` | none | A few sentences on the front page; blank lines separate paragraphs |
| `EIRIN_GALLERY_THEME` | `theme` | `blue` | `blue`, `red` or `grey` |
| `EIRIN_GALLERY_VIEW` | `view` | `grid` | Page it opens on: `grid`, `atlas`, `universe` or `slideshow` |
| `EIRIN_GALLERY_HOME_URL` | `homeUrl` | none | Adds a link in the header (an `http(s)` URL or a path on the same site), e.g. back to your landing page |
| `EIRIN_GALLERY_HOME_LABEL` | `homeLabel` | `About this project` | Text of that link |

```json
{ "title": "My night sky", "subtitle": "Seestar S50", "theme": "red", "view": "slideshow" }
```

Pictures can be linked to: `/#/atlas`, `/#/universe`, `/#/slideshow`, or `/#/image/<id>` (what the address bar shows while a picture is open).

A picture is up to two files: the processed FITS (full dynamic range, heavy) and its PNG/JPEG/TIFF export. Eirin pairs them when they sit in the same folder with the same name, and you can link two differently named files by hand in the Library (select both, **⛓ Link**). Marking either one public publishes both. Visitors see the export by default and can switch to the FITS with the **HQ** button (or `Q`); a picture without a FITS says so. The Sky Atlas places a picture from its FITS's plate solution, so pictures with no solved FITS aren't on it.

## Siril scripts

Standalone Python scripts for Siril, in [`siril/`](siril/README.md). They don't need the Eirin app and are released separately (look for their names on the [Releases page](https://github.com/hawawa4/eirin/releases)):

- [EirinStack](siril/stack/): stacks a Siril working folder on the GPU with eirin-stack.
- [EirinSharpStar](siril/sharpstar/): AI star sharpening for linear and stretched images.
- [EirinBGE](siril/bge/): AI background and gradient extraction for linear images.

## Configuration

| Variable | Default | Purpose |
|----------|---------|---------|
| `EIRIN_DB_PATH` | Platform config dir (see below) | Where the SQLite database lives |
| `EIRIN_MCP_PORT` | `7071` | Desktop only: port of the MCP server, on `127.0.0.1` |
| `EIRIN_PORT` | `7070` | Desktop only: port for the REST API (`/api/status`, `/api/frames`, `/api/image`). Set it if 7070 is taken. The server build has no REST API |
| `EIRIN_ROOT` | `/library` in the image | Server build only: where the library is mounted. Required |
| `WAILS_SERVER_HOST`, `WAILS_SERVER_PORT` | `0.0.0.0`, `8080` in the image | Server build only: the web UI listener |
| `EIRIN_CACHE_DIR` | See below | Where rendered previews are cached (in a `previews` folder inside it) |
| `EIRIN_PREVIEW_CACHE_MB` | `2048` | Size limit of the preview cache; least recently viewed images go first. `0` turns the disk cache off |
| `EIRIN_PREVIEW_WARM` | on | Server build only: `0` stops it from rendering the gallery's previews in the background after each snapshot |
| `EIRIN_GALLERY_*`, `EIRIN_GALLERY_CONFIG` | | Server build only: the gallery's title, texts and theme; see [Headless server](#headless-server) |

The server image defaults `EIRIN_DB_PATH` to `/data/library.db`. That file is disposable, as it's rebuilt from the next snapshot. Rendered previews are cached next to it in `/data/previews` (on the desktop: `~/.cache/eirin/previews` on Linux, the platform cache directory elsewhere), so they survive restarts; deleting the folder is always safe.

Default database location:

| Platform | Path |
|----------|------|
| Linux | `~/.config/eirin/prefs.db` |
| macOS | `~/Library/Application Support/eirin/prefs.db` |
| Windows | `%AppData%\eirin\prefs.db` |

## Development

The backend is Go, the frontend is Svelte and TypeScript, and [Wails v3](https://wails.io) joins the two. You need:

| Tool | Version |
|------|---------|
| Go | 1.26+ |
| Node.js | 22+ |
| [just](https://github.com/casey/just) | any recent |
| Rust | 1.86, only for `eirin-stack` |

On Ubuntu 22.04+ and derivatives, also `sudo apt install libgtk-3-dev libwebkit2gtk-4.1-dev`.

```sh
just install-wails      # the Wails CLI, at the version go.mod uses
just install-backend
just install-frontend
go install honnef.co/go/tools/cmd/staticcheck@latest   # for just lint
```

The `Justfile` expects the Go tools in `~/go/bin` or `/usr/local/go/bin`. Install the Wails CLI with `just install-wails` on Linux, not by hand: it needs the `gtk3` build tag, or it looks for GTK4. On macOS and Windows install it without the tag.

### Commands

The main ones; run `just` on its own to list them all.

| Command | |
|---------|-|
| `just dev` | Live-reload dev mode |
| `just build` | Production build into `bin/`, with `eirin-stack` if Rust is installed |
| `just test` / `just test-server` | Go unit tests, for the desktop and the server build |
| `just check` | Type-check Go and TypeScript |
| `just lint` / `just format` | staticcheck, ESLint and Prettier check / Prettier write |
| `just bindings` | Regenerate the Wails TypeScript bindings |
| `just server-dev <library>` | Build the public gallery and run it at `http://127.0.0.1:8090` |
| `just build-stacker` / `just test-stacker` | Build or test `eirin-stack` |

To build the server image locally: `docker build -t eirin-server .`

### Project layout

| Folder | |
|--------|-|
| `internal/` | The Go backend, one package per responsibility. `app` is the layer bound to Wails and should stay thin: put new logic in its own package |
| `frontend/` | The Svelte frontend, for the desktop app and the public gallery. `frontend/bindings/` is generated; don't edit it by hand |
| `stacker/` | `eirin-stack` (Rust), a separate program that Eirin runs |
| `siril/` | The Siril scripts (Python), see [siril/README.md](siril/README.md) |
| `landingpage/` | The website (Astro), see [landingpage/README.md](landingpage/README.md). It shares the screenshots in `docs/img/` and the clips in `docs/vid/` |

[CLAUDE.md](CLAUDE.md) has the detailed notes on the architecture, conventions and testing. Read it before changing the server build in particular: it's public, and must never expose the library.

Bug reports and suggestions are welcome: [open an issue](https://github.com/hawawa4/eirin/issues).

## Similar software

- [Astro Catalogue Viewer](https://github.com/thebioguy/Astro-Catalogue-Viewer): catalogues your images automatically, with a feel like a bird-watching journal. It doesn't help with processing, but it's very good for viewing finished images.
- [SSLM](https://github.com/AstroNoob-Tools/SSLM): Windows only, focused entirely on Seestars.

## License

MIT, see [LICENSE.md](LICENSE.md), except `stacker/`, `siril/sharpstar/baselines/graxpert_deconv.py` and `siril/bge/baselines/graxpert_bge.py`.

`stacker/` (`eirin-stack`) is a separate program under the GNU GPL v3 or later (see [stacker/LICENSE](stacker/LICENSE)). It started as a copy of [darkroom](https://github.com/tks98/darkroom). Eirin runs it as an external program and shares no code with it.

`siril/sharpstar/baselines/graxpert_deconv.py` and `siril/bge/baselines/graxpert_bge.py` are ports of GraXpert's code under the GPL v3, used only to benchmark EirinSharpStar and EirinBGE against GraXpert. They are not part of the Siril scripts.
