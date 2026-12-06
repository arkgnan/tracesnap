# Third-Party Software Licenses & Attribution

TraceSnap interacts with external CLI utilities (discovered from `PATH` or downloaded on demand to the user data directory) and links open-source Go and frontend packages. Each component remains governed by its respective upstream license.

---

## 1. On-Demand External Runtime Tools (Separate Process Execution)

### 1.1 Android Debug Bridge (`adb`) — Android SDK Platform-Tools
* **Upstream:** Google / Android Open Source Project (`https://developer.android.com/tools/releases/platform-tools`)
* **SPDX License:** `Apache-2.0` (`https://www.apache.org/licenses/LICENSE-2.0`)
* **Integration:** Executed as an external process / local TCP daemon (`127.0.0.1:5037`) for USB & Wireless debugging, reverse port forwarding, and browser socket discovery.

### 1.2 `scrcpy`
* **Upstream:** Copyright (C) 2018 Genymobile / Romain Vimont (`https://github.com/Genymobile/scrcpy`)
* **SPDX License:** `Apache-2.0` (`https://www.apache.org/licenses/LICENSE-2.0`)
* **Integration:** Executed as an external process for *Showcase Mode* interactive mirroring and zero-copy H.264 mobile screen capture.

### 1.3 `ffmpeg`
* **Upstream:** FFmpeg Developers (`https://ffmpeg.org`)
* **SPDX License:** `LGPL-2.1-or-later` (`https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html`) — or `GPL-2.0-or-later` when using a user-installed system FFmpeg build compiled with optional `libx264`.
* **Integration & Compliance Notes:**
  * TraceSnap does **not** link against `libavcodec` / `libavformat` in-process; it invokes `ffmpeg` strictly as a standalone CLI subprocess over standard I/O pipes (`os/exec`).
  * Hardware encoders (`h264_nvenc`, `h264_vaapi`, `h264_qsv`, `h264_amf`, `h264_videotoolbox`) are prioritized automatically, with software H.264 encoding used only when no GPU encoder is available on the host.
  * Source archives for official FFmpeg releases are published at `https://ffmpeg.org/download.html`.

---

## 2. Direct Go Module Dependencies (`go.mod`)

| Package | Repository | SPDX License |
|---|---|---|
| `github.com/wailsapp/wails/v2` | `https://github.com/wailsapp/wails` | `MIT` |
| `github.com/gorilla/websocket` | `https://github.com/gorilla/websocket` | `BSD-2-Clause` |
| `github.com/godbus/dbus/v5` | `https://github.com/godbus/dbus` | `BSD-2-Clause` |
| `github.com/skip2/go-qrcode` | `https://github.com/skip2/go-qrcode` | `MIT` |

---

## 3. Frontend & Build Ecosystem (`frontend/package.json`)

| Package | Repository | SPDX License |
|---|---|---|
| `svelte` (v5) | `https://github.com/sveltejs/svelte` | `MIT` |
| `tailwindcss` (v4) | `https://github.com/tailwindlabs/tailwindcss` | `MIT` |
| `vite` | `https://github.com/vitejs/vite` | `MIT` |
| `typescript` | `https://github.com/microsoft/TypeScript` | `Apache-2.0` |
