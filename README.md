# TraceSnap — Local-First Mobile & Desktop Web Inspector

**TraceSnap** is a cross-platform (Windows, Linux, and macOS) web inspection utility built with **Go + Wails v2 + Svelte 5**, designed to test, record, and diagnose web applications on Android devices and isolated desktop browsers without relying on cloud servers.

## Key Features

* **Dual Protocol Engine (Chromium CDP & Firefox Gecko RDP):** Inspect active tabs in Chrome, Edge, Brave, Opera, and Firefox on both Android & Desktop.
* **Zero-Config Local Tunneling:** Forward local ports (`localhost:3000`, `8000`, `5173`) and `.test` virtual hosts (Laravel Herd / Valet) directly to Android devices via `adb reverse`.
* **Showcase Mode & Wireless ADB QR:** *Always-on-top* phone screen mirroring via `scrcpy` and Android 11+ Wi-Fi pairing with QR Code scanning.
* **Hardware-Accelerated Screen Recording:** Desktop screen recording (including Wayland ScreenCast Portal + PipeWire support) and Android recording using VA-API, NVENC, QuickSync, or VideoToolbox.
* **In-App Video Editor:** Trim, split, delete, reorder, per-segment speed-up (1.5×/2×/4×) and text labels on recordings with instant, render-free preview. Export runs FFmpeg once — lossless stream copy when cuts land on keyframes, otherwise a single hardware-accelerated pass.
* **Live Telemetry & Interactive Debugging:**
  * Virtualized Console Logs & Failed Network Requests (`4xx`/`5xx`) with **Edit & Resend Request** (CORS bypass or via browser context).
  * **Point-and-Click DOM Inspector** with DOM Diff tracking and Reset Element.
  * **Screenshot Annotator** (arrows, rectangles, text, blur/censor sensitive data) with direct copy to native clipboard.
* **Portable Mode (`./data/`):** Supports portable storage without system installation.

---

## Cross-OS Installation Guide

Download the latest release assets from [GitHub Releases](https://github.com/arkgnan/tracesnap/releases).

### 1. Windows (Windows 10 / 11 x64)
* **Portable ZIP:** Download and extract `TraceSnap-<version>-windows-portable.zip`, then run `tracesnap.exe`.
* **Portable Mode (`./data`):** The archive includes a `data/` folder next to `tracesnap.exe` so settings and caches stay portable without system installation (can also be toggled in **Settings**).

### 2. Linux (Ubuntu / Debian / Arch / CachyOS — X11 & Wayland)
* **Debian / Ubuntu (`.deb`):**
  ```bash
  sudo apt install ./tracesnap_<version>_amd64.deb
  ```
* **Universal AppImage (`.AppImage`):**
  ```bash
  chmod +x TraceSnap-<version>-x86_64.AppImage
  ./TraceSnap-<version>-x86_64.AppImage
  ```
* **Optional System Dependencies (if not using bundled packages):** `android-tools` (adb), `scrcpy`, `ffmpeg`, and `wl-clipboard` (Wayland) or `xclip` (X11).

### 3. macOS (Apple Silicon & Intel)
* Open `TraceSnap-<version>-universal.dmg` and drag `TraceSnap.app` to the Applications folder.
* Since initial releases use *ad-hoc* code signing, remove the Gatekeeper quarantine attribute before launching the app for the first time:
  ```bash
  xattr -cr /Applications/TraceSnap.app
  ```
* Launch **TraceSnap** from Launchpad or the Applications folder.

## Building from Source (Development)

Ensure **Go 1.26+** and **Bun** (or Node.js 22+) are installed, then install **Wails CLI v2** and make sure Go's `bin` directory is in your `PATH`:

```bash
# 1. Install Wails CLI v2
go install github.com/wailsapp/wails/v2/cmd/wails@latest

# 2. Ensure Go bin directory is on PATH (pick your shell):
# Linux / macOS:
export PATH="$PATH:$(go env GOPATH)/bin"
# Windows (Git Bash):
export PATH="$PATH:$(cygpath -u "$(go env GOPATH)")/bin"
# Windows (PowerShell):
# $env:Path += ";$(go env GOPATH)\bin"

# 3. Install frontend dependencies
bun install --cwd frontend

# 4. Run in development mode
wails dev                    # Windows / macOS
wails dev -tags webkit2_41   # Linux (Ubuntu 24.04+ / Fedora 40+ / Arch)

# 5. Build production binary
wails build                  # Windows / macOS
wails build -tags webkit2_41 # Linux (Ubuntu 24.04+ / Fedora 40+ / Arch)
```

## Code Signing Policy

Free code signing provided by [SignPath.io](https://signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).

For team roles, build provenance, and privacy disclosures, see [CODE_SIGNING_POLICY.md](./CODE_SIGNING_POLICY.md).

## License & Third-Party Attribution
TraceSnap source code is licensed under the MIT License. License compliance details for external components (ADB, `scrcpy`, and FFmpeg) are listed in [THIRD_PARTY_LICENSES.md](./THIRD_PARTY_LICENSES.md).
