# Third-Party Software Licenses & Attribution

TraceSnap interacts with and/or bundles the following third-party software components. Each component remains subject to its original license terms.

---

## 1. Android Debug Bridge (ADB) — Android SDK Platform-Tools
* **Source:** Google / Android Open Source Project (`https://developer.android.com/tools/releases/platform-tools`)
* **License:** **Apache License, Version 2.0**
* **Usage:** Used for Android device detection via USB/Wi-Fi, port forwarding (`adb reverse` / `adb forward`), and browser tab inspection bridge.
* **License Text:** `http://www.apache.org/licenses/LICENSE-2.0`

---

## 2. scrcpy
* **Copyright:** Copyright (C) 2018 Genymobile / Romain Vimont (`https://github.com/Genymobile/scrcpy`)
* **License:** **Apache License, Version 2.0**
* **Usage:** Used for *Showcase Mode* (real-time Android device screen mirroring) and as an H.264 video stream source for mobile screen recording.
* **License Text:** `http://www.apache.org/licenses/LICENSE-2.0`

---

## 3. FFmpeg (Minimal Build)
* **Source:** FFmpeg Developers (`https://ffmpeg.org`)
* **License:** **GNU Lesser General Public License (LGPL) version 2.1 or later**
* **Usage:** Used for H.264 stream *remuxing* without re-encoding (`-c:v copy`), desktop screen recording video encoding, video duration detection, and preview frame extraction.
* **LGPL v2.1+ Compliance:**
  * TraceSnap invokes the `ffmpeg` binary as a separate external process (*separate executable invocation*) and does not statically link GPL-only libraries.
  * The bundled binary uses a minimal configuration free of GPL components (`--disable-gpl --disable-nonfree`).
  * Full FFmpeg source code matching the bundled binary version is available at `https://ffmpeg.org/download.html`.
* **License Text:** `https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html`

---

## 4. Go & Frontend Open-Source Libraries
* **Wails v2** — MIT License (`https://github.com/wailsapp/wails`)
* **gorilla/websocket** — BSD-2-Clause License (`https://github.com/gorilla/websocket`)
* **skip2/go-qrcode** — MIT License (`https://github.com/skip2/go-qrcode`)
* **Svelte & Tailwind CSS** — MIT License
