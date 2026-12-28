# Ensure Go tools and Wails are on PATH for every recipe
export PATH := env_var('HOME') + "/go/bin:/usr/local/go/bin:" + env_var('HOME') + "/.cargo/bin:" + env_var('PATH')

# List available recipes
default:
    @just --list

# ── Development ──────────────────────────────────────────────────────────────

# Also builds eirin-stack (if Rust is installed) and links it next to bin/eirin, where
# Eirin looks for it: no setting needed, and `just build-stacker` updates it live.
#
# Live-reload dev mode (Wails rebuilds Go, Vite does Svelte HMR; eirin-stack linked into bin/)
dev: (stacker-into-bin "link")
    wails3 dev -config ./build/config.yml

# ── Build ─────────────────────────────────────────────────────────────────────

# Build only the Svelte frontend into frontend/dist/
build-frontend:
    cd frontend && npm run build

# Build the public gallery's frontend (embedded by the server build) into frontend/dist-gallery/
build-gallery:
    cd frontend && npm run build:gallery

# Build only the Backend
build-backend:
    go build ./

# Run Go unit tests
test:
    go test ./internal/...

# Run Go unit tests against the headless server build (read-only viewer).
# CGO off like the Docker build: no GTK/WebKit needed, and -tags here would
# otherwise replace GOFLAGS' gtk3 tag and pull in Wails' GTK4 cgo code.
test-server:
    CGO_ENABLED=0 go test -tags server ./internal/...

# Type-check Go and TypeScript without producing binaries
check:
    go build ./...
    cd frontend && npm run check

# Build a production binary — Linux
build:
    wails3 build PRODUCTION=true
    @just stacker-into-bin copy

# Build for Linux (explicit)
build-linux:
    wails3 build -platform linux/amd64

# Build for Windows (cross-compile via Wails)
build-windows:
    wails3 build -platform windows/amd64

# Build for macOS Apple Silicon
build-macos-arm:
    wails3 build -platform darwin/arm64

# Build headless server binary (no GUI, for Docker); run `just build-gallery` first, it embeds frontend/dist-gallery
build-server:
    go build -tags server -ldflags="-s -w" -o eirin-server .

# Reads the snapshot the desktop app publishes to <root>/.eirin/. Built like
# the Docker image (no cgo); its own database lives in .dev-server/. Set
# EIRIN_GALLERY_* variables (see the README) to try a title, theme, etc.
#   just server-dev /media/superfast/Photos/Astro [port]
# Run the public gallery locally for QA (http://127.0.0.1:8090)
server-dev root port="8090": build-gallery
    CGO_ENABLED=0 go build -tags server -o eirin-server .
    @echo "Eirin gallery: http://127.0.0.1:{{port}}  (library: {{root}})"
    EIRIN_ROOT="{{root}}" EIRIN_DB_PATH="{{justfile_directory()}}/.dev-server/library.db" \
        WAILS_SERVER_HOST=127.0.0.1 WAILS_SERVER_PORT={{port}} ./eirin-server

# ── Native stacker (stacker/: eirin-stack, Rust, GPL-3.0-or-later) ─────────

# Build eirin-stack into stacker/target/release/ (one file: ONNX Runtime is linked in)
build-stacker:
    cd stacker && cargo build --release

# mode: link = a symlink, for dev; copy = a real file, for builds. Skipped without Rust.
#
# Build eirin-stack and put it in bin/ next to eirin, where Eirin finds it on its own
[script("bash")]
stacker-into-bin mode="copy":
    set -euo pipefail
    if ! command -v cargo >/dev/null; then
        echo "eirin-stack: no Rust toolchain (cargo), skipped; the native stacker won't be available" >&2
        exit 0
    fi
    just build-stacker
    mkdir -p bin
    if [ "{{mode}}" = link ]; then
        ln -sfn ../stacker/target/release/eirin-stack bin/eirin-stack
    else
        cp --remove-destination stacker/target/release/eirin-stack bin/eirin-stack
    fi

# Run eirin-stack's unit tests (the GPU ones skip without a GPU)
test-stacker:
    cd stacker && cargo test --release --lib

# The job contract, then a whole project stack through the app; uses the binary
# `just build-stacker` made. Example: just test-stacker-e2e /path/to/lights
#
# Run Eirin's Go side against the real eirin-stack on the first 12 subs of a folder
test-stacker-e2e subs:
    EIRIN_STACK_E2E_EXE="{{justfile_directory()}}/stacker/target/release/eirin-stack" \
        EIRIN_STACK_E2E_SUBS="{{subs}}" \
        go test ./internal/stacking ./internal/app -run 'NativeReal$' -v -count=1

# ── Siril scripts (siril/: Python, run inside Siril) ─────────────────────────

# Needs siril/.venv (see siril/README.md). Builds dist/EirinSharpStar/ from the shipped model first.
#
# Test EirinSharpStar: build the script, then the GUI self-test with a fake Siril
sharpstar-test ck="runs/v4ft/ship.pt":
    cd siril/sharpstar && ./py tools/build_plugin.py {{ck}} test
    cd siril/sharpstar && QT_QPA_PLATFORM=offscreen ./py tools/gui_selftest.py data_cache/bench/m15_lin.npy

# Publish with the gh command in siril/sharpstar/tools/make_release.py (tag sharpstar-v<version>,
# --latest=false so the app's updater never sees it). Example: just sharpstar-release 0.5.0
#
# Build the EirinSharpStar release zip into siril/sharpstar/dist/ (needs a CHANGELOG.md entry)
sharpstar-release version ck="runs/v4ft/ship.pt":
    cd siril/sharpstar && ./py tools/make_release.py {{ck}} {{version}}

# Needs siril/.venv, the model in siril/bge/runs/, GraXpert's AI model and the test stacks in
# siril/bge/data_cache/realneb/ (see siril/bge/docs/DEVELOPMENT.md). Builds dist/EirinBGE/ first.
#
# Test EirinBGE: unit tests, then the built script (command line, GraXpert options, window) with a fake Siril
bge-test ck="runs/a9/ck_16000.pt" image="data_cache/realneb/Stacked_1356_NGC1909deep_20.0s.fit":
    cd siril/bge && ./py tests/test_graxpert_model.py && ./py tests/test_level.py
    cd siril/bge && ./py tools/build_plugin.py {{ck}} --version test
    cd siril/bge && ./py tests/plugin/t_install.py && ./py tests/plugin/t_cli.py && ./py tests/plugin/t_plus.py
    cd siril/bge && ./py tests/plugin/t_gui.py "{{image}}" && ./py tests/plugin/t_gui2.py "{{image}}"

# Publish with the gh command in siril/bge/tools/make_release.py (tag bge-v<version>,
# --latest=false so the app's updater never sees it). Example: just bge-release 0.5.0
#
# Build the EirinBGE release zip into siril/bge/dist/ (needs a CHANGELOG.md entry)
bge-release version ck="runs/a9/ck_16000.pt":
    cd siril/bge && ./py tools/make_release.py {{ck}} {{version}}

# Run EirinStack's unit tests (fake Siril, fake eirin-stack; the window offscreen)
stack-script-test:
    cd siril/stack && QT_QPA_PLATFORM=offscreen ./py -m unittest discover -s tests

# For testing only: the eirin-stack in it needs this machine's glibc. Releases are built by CI.
#
# Build an EirinStack zip (script + this machine's eirin-stack) into siril/stack/dist/
stack-script-zip version: build-stacker
    cd siril/stack && ./py tools/make_release.py {{version}}

# Bump VERSION in siril/stack/EirinStack.py and add a CHANGELOG.md section first. Pushes the tag
# stack-v<version>; .github/workflows/siril-stack.yml then builds the zip on ubuntu-22.04 and
# publishes it (never as the latest release). Example: just stack-script-release 0.1.0
#
# Release EirinStack: check the version, push the tag, let CI build and publish
[script("bash")]
stack-script-release version:
    set -euo pipefail
    (cd siril/stack && ./py tools/make_release.py --check {{version}})
    git fetch -q origin main
    if ! git merge-base --is-ancestor HEAD origin/main; then
        echo "HEAD isn't on origin/main: push it first" >&2; exit 1
    fi
    if [ -n "$(git status --porcelain -- siril/stack)" ]; then
        echo "siril/stack has uncommitted changes" >&2; exit 1
    fi
    git tag -a "stack-v{{version}}" -m "EirinStack {{version}}"
    git push origin "stack-v{{version}}"
    echo "Tagged stack-v{{version}}; follow the build with: gh run watch \$(gh run list --workflow siril-stack.yml -L1 --json databaseId -q '.[0].databaseId')"

# Regenerate the TypeScript Wails bindings into frontend/bindings/
bindings:
    wails3 generate bindings -f '-tags gtk3' -clean=true -ts

# ── Docker ───────────────────────────────────────────────────────────────────

# Build the Linux binary inside Docker; output written to ./dist/eirin
docker-build:
    DOCKER_BUILDKIT=1 docker build --output type=local,dest=dist .

# ── Linting & Formatting ─────────────────────────────────────────────────────

# Run all linters (Go staticcheck + frontend ESLint/Prettier)
lint: lint-go lint-frontend

# Run staticcheck on all Go packages
lint-go:
    staticcheck ./...

# Run ESLint + Prettier check on the frontend
lint-frontend:
    cd frontend && npm run lint

# Format frontend source with Prettier
format:
    cd frontend && npm run format

# ── Landing page ─────────────────────────────────────────────────────────────

# Live-reload dev server for the Astro landing page in landingpage/
landing-dev:
    cd landingpage && npm run dev

# Build the static landing page into landingpage/dist/
landing-build:
    cd landingpage && npm run build

# Build the landing page's nginx image locally (context is the repo root, for docs/img and docs/vid)
landing-docker:
    docker build -f landingpage/Dockerfile -t eirin-landingpage .

# Type-check (astro check) and Prettier-check the landing page
landing-check:
    cd landingpage && npm run check && npm run lint

# ── Utilities ────────────────────────────────────────────────────────────────

# Install frontend npm dependencies
install-frontend:
    cd frontend && npm install

# Install landing page npm dependencies
install-landing:
    cd landingpage && npm install

install-backend:
    go mod tidy

# Install the Wails CLI (wails3) at the version go.mod uses; run it again after updating Wails
install-wails:
    go install {{ if os() == "linux" { "-tags gtk3" } else { "" } }} github.com/wailsapp/wails/v3/cmd/wails3@$(go list -m -f '{{{{.Version}}' github.com/wailsapp/wails/v3)

# Remove all build artifacts
clean:
    rm -rf frontend/dist frontend/dist-gallery build/bin dist eirin-server landingpage/dist
