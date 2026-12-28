# syntax=docker/dockerfile:1

# The image release.yml packages the app in: the system libraries, the tools, eirin-stack
# already built, and Go/npm caches already filled. Built and pushed by builder.yml, which
# names it after a hash of everything it depends on, so a release never gets an outdated one.
#
# Ubuntu 22.04 on purpose: a binary built on a newer distro needs a newer glibc, and the
# AppImage bundles this distro's GTK and WebKit.

FROM golang:1.26-bookworm AS go
FROM node:22-bookworm-slim AS node

FROM ubuntu:22.04 AS base
# Changes every week, so that the libraries get their security updates.
ARG WEEK=dev
ENV DEBIAN_FRONTEND=noninteractive
RUN echo "packages of week $WEEK" \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
        build-essential ca-certificates curl file git pkg-config zip \
        libgtk-3-dev libwebkit2gtk-4.1-dev libglib2.0-dev-bin libgdk-pixbuf2.0-dev \
        librsvg2-common librsvg2-dev libgirepository1.0-dev patchelf desktop-file-utils imagemagick \
    && rm -rf /var/lib/apt/lists/*

# eirin-stack (stacker/, Rust, GPL-3.0-or-later). rustup installs the toolchain pinned in
# stacker/rust-toolchain.toml; ONNX Runtime is linked in.
FROM base AS stacker
# libssl-dev: only for the build script that downloads ONNX Runtime.
RUN apt-get update && apt-get install -y --no-install-recommends libssl-dev
RUN curl -fsSL --retry 3 https://sh.rustup.rs | sh -s -- -y --default-toolchain none
ENV PATH=/root/.cargo/bin:$PATH
WORKDIR /src/stacker
COPY stacker/ ./
RUN cargo build --release --locked && target/release/eirin-stack --version

FROM base AS tools
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
# Fixed places: a job's HOME isn't the image's.
ENV GOCACHE=/cache/go-build GOMODCACHE=/cache/go-mod npm_config_cache=/cache/npm \
    PATH=/opt/linuxdeploy:/usr/local/go/bin:$PATH

ARG NFPM_VERSION=2.48.0
RUN curl -fsSL --retry 3 "https://github.com/goreleaser/nfpm/releases/download/v${NFPM_VERSION}/nfpm_${NFPM_VERSION}_Linux_x86_64.tar.gz" \
    | tar -xz -C /usr/local/bin nfpm

# The GTK plugin has no releases, so it's pinned to a commit. It comes from the API, with the
# workflow's token: anonymous raw.githubusercontent.com downloads from runners can be refused.
ARG GTK_PLUGIN_COMMIT=3b67a1d1c1b0c8268f57f2bce40fe2d33d409cea
RUN --mount=type=secret,id=github_token \
    mkdir -p /opt/linuxdeploy && cd /opt/linuxdeploy \
    && curl -fsSL --retry 3 -o linuxdeploy.AppImage https://github.com/linuxdeploy/linuxdeploy/releases/download/continuous/linuxdeploy-x86_64.AppImage \
    && token="$(cat /run/secrets/github_token 2>/dev/null || true)" \
    && curl -fsSL --retry 3 ${token:+-H "Authorization: Bearer $token"} -H "Accept: application/vnd.github.raw" -o linuxdeploy-plugin-gtk.sh \
        "https://api.github.com/repos/linuxdeploy/linuxdeploy-plugin-gtk/contents/linuxdeploy-plugin-gtk.sh?ref=$GTK_PLUGIN_COMMIT" \
    && chmod +x linuxdeploy.AppImage linuxdeploy-plugin-gtk.sh

# A production build, only for what it leaves in the caches. The CLI must match the library
# (it generates the bindings), so its version comes from go.mod.
FROM tools AS warm
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download \
    && GOCACHE=/tmp/go-build GOBIN=/out go install -tags gtk3 github.com/wailsapp/wails/v3/cmd/wails3@"$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3)"
COPY . .
RUN PATH=/out:$PATH wails3 build PRODUCTION=true && test -x bin/eirin
# Go only needs these to unpack a module, which is done.
RUN find /cache/go-mod/cache/download -name '*.zip' -delete

FROM tools
COPY --from=warm /out/wails3 /usr/local/bin/wails3
COPY --from=stacker /src/stacker/target/release/eirin-stack /opt/eirin-stack
# One layer each, so that they download side by side.
COPY --from=warm /cache/go-mod /cache/go-mod
COPY --from=warm /cache/go-build /cache/go-build
COPY --from=warm /cache/npm /cache/npm
