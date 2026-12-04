# Third-Party Software Licenses & Attribution

TraceSnap berinteraksi dengan dan/atau membundel komponen perangkat lunak pihak ketiga berikut. Setiap komponen tetap tunduk pada ketentuan lisensi aslinya.

---

## 1. Android Debug Bridge (ADB) — Android SDK Platform-Tools
* **Sumber:** Google / Android Open Source Project (`https://developer.android.com/tools/releases/platform-tools`)
* **Lisensi:** **Apache License, Version 2.0**
* **Keterangan Penggunaan:** Digunakan untuk deteksi perangkat Android via USB/Wi-Fi, penerusan port (`adb reverse` / `adb forward`), serta jembatan inspeksi tab browser.
* **Teks Lisensi:** `http://www.apache.org/licenses/LICENSE-2.0`

---

## 2. scrcpy
* **Hak Cipta:** Copyright (C) 2018 Genymobile / Romain Vimont (`https://github.com/Genymobile/scrcpy`)
* **Lisensi:** **Apache License, Version 2.0**
* **Keterangan Penggunaan:** Digunakan pada fitur *Showcase Mode* (pencerminan layar perangkat Android secara real-time) dan sumber aliran video H.264 untuk perekaman layar ponsel.
* **Teks Lisensi:** `http://www.apache.org/licenses/LICENSE-2.0`

---

## 3. FFmpeg (Minimal Build)
* **Sumber:** FFmpeg Developers (`https://ffmpeg.org`)
* **Lisensi:** **GNU Lesser General Public License (LGPL) version 2.1 or later**
* **Keterangan Penggunaan:** Digunakan untuk *remuxing* stream H.264 tanpa re-encode (`-c:v copy`), encoding video rekaman layar desktop, deteksi durasi video, dan ekstraksi frame pratinjau.
* **Kepatuhan LGPL v2.1+:**
  * TraceSnap menjalankan binary `ffmpeg` sebagai proses eksternal terpisah (*separate executable invocation*) dan tidak menautkan (*static linking*) pustaka berlisensi GPL-only.
  * Binary bundel yang disertakan menggunakan konfigurasi minimal bebas komponen GPL (`--disable-gpl --disable-nonfree`).
  * Kode sumber lengkap FFmpeg yang sesuai dengan versi binary bundel tersedia di `https://ffmpeg.org/download.html`.
* **Teks Lisensi:** `https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html`

---

## 4. Pustaka Go & Frontend Open Source
* **Wails v2** — MIT License (`https://github.com/wailsapp/wails`)
* **gorilla/websocket** — BSD-2-Clause License (`https://github.com/gorilla/websocket`)
* **skip2/go-qrcode** — MIT License (`https://github.com/skip2/go-qrcode`)
* **Svelte & Tailwind CSS** — MIT License