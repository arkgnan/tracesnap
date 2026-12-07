# TraceSnap — Local-First Mobile & Desktop Web Inspector

**TraceSnap** is a cross-platform (Windows, Linux, and macOS) web inspection utility built with **Go + Wails v2 + Svelte 5**, designed to test, record, and diagnose web applications on Android devices and isolated desktop browsers without relying on cloud servers.

## Key Features

* **Dual Protocol Engine (Chromium CDP & Firefox Gecko RDP):** Inspect active tabs in Chrome, Edge, Brave, Opera, and Firefox on both Android & Desktop.
* **Zero-Config Local Tunneling:** Forward local ports (`localhost:3000`, `8000`, `5173`) and `.test` virtual hosts (Laravel Herd / Valet) directly to Android devices via `adb reverse`.
* **Showcase Mode & Wireless ADB QR:** *Always-on-top* phone screen mirroring via `scrcpy` and Android 11+ Wi-Fi pairing with QR Code scanning.
* **Hardware-Accelerated Screen Recording:** Desktop screen recording (including Wayland ScreenCast Portal + PipeWire support) and Android recording using VA-API, NVENC, QuickSync, or VideoToolbox.
* **Live Telemetry & Interactive Debugging:**
  * Virtualized Console Logs & Failed Network Requests (`4xx`/`5xx`) with **Edit & Resend Request** (CORS bypass or via browser context).
  * **Point-and-Click DOM Inspector** with DOM Diff tracking and Reset Element.
  * **Screenshot Annotator** (arrows, rectangles, text, blur/censor sensitive data) with direct copy to native clipboard.
* **Portable Mode (`./data/`):** Supports portable storage without system installation.

---

## Cross-OS Installation Guide

### 1. Windows (Windows 10 / 11 x64)
* **Installer:** Run `TraceSnap-1.0.0-amd64-installer.exe` and follow the installation wizard.
* **Portable Mode:** Extract `TraceSnap-1.0.0-windows-portable.zip`, then enable **Portable Mode (`./data`)** in **Settings** (or create a `data` folder next to `TraceSnap.exe`).

### 2. Linux (Ubuntu / Debian / Arch / CachyOS — X11 & Wayland)
* **Debian / Ubuntu (`.deb`):**
  ```bash
  sudo apt install ./tracesnap_1.0.0_amd64.deb
  ```
* **Universal AppImage (`.AppImage`):**
  ```bash
  chmod +x tracesnap_1.0.0_amd64.AppImage
  ./tracesnap_1.0.0_amd64.AppImage
  ```
* **Optional System Dependencies (if not using bundled packages):** `android-tools` (adb), `scrcpy`, `ffmpeg`, and `wl-clipboard` (Wayland) or `xclip` (X11).

### 3. macOS (Apple Silicon & Intel)
* Open `TraceSnap-1.0.0-beta.1.dmg` and drag `TraceSnap.app` to the Applications folder.
* Since initial releases use *ad-hoc* code signing, remove the Gatekeeper quarantine attribute before launching the app for the first time:
  ```bash
  xattr -cr /Applications/TraceSnap.app
  ```
* Launch **TraceSnap** from Launchpad or the Applications folder.

## Building from Source (Development)
Ensure **Go 1.26+**, **Bun** (or Node.js 22+), and **Wails CLI v2** are installed:
```bash
# 1. Install frontend dependencies
bun install --cwd frontend

# 2. Run in development mode (use -tags webkit2_41 on Ubuntu 24.04+ / Fedora 40+ / Arch)
wails dev -tags webkit2_41

# 3. Build production binary
wails build -tags webkit2_41
```

## Code Signing Policy

Free code signing provided by [SignPath.io](https://signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).

For team roles, build provenance, and privacy disclosures, see [CODE_SIGNING_POLICY.md](./CODE_SIGNING_POLICY.md).

## License & Third-Party Attribution
TraceSnap source code is licensed under the MIT License. License compliance details for external components (ADB, `scrcpy`, and FFmpeg) are listed in [THIRD_PARTY_LICENSES.md](./THIRD_PARTY_LICENSES.md).
