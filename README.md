# TraceSnap — Local-First Mobile & Desktop Web Inspector

**TraceSnap** adalah utilitas inspeksi web lintas platform (Windows, Linux, dan macOS) berbasis **Go + Wails v2 + Svelte 5** yang dirancang untuk menguji, merekam, dan mendiagnosis aplikasi web di perangkat Android maupun browser desktop terisolasi tanpa ketergantungan server cloud.

## Fitur Utama

* **Dual Protocol Engine (Chromium CDP & Firefox Gecko RDP):** Inspeksi tab aktif di Chrome, Edge, Brave, Opera, maupun Firefox Android & Desktop.
* **Zero-Config Local Tunneling:** Teruskan port lokal (`localhost:3000`, `8000`, `5173`) maupun virtual host `.test` (Laravel Herd / Valet) langsung ke perangkat Android melalui `adb reverse`.
* **Showcase Mode & Wireless ADB QR:** Mirroring layar ponsel *always-on-top* via `scrcpy` serta pairing Wi-Fi Android 11+ dengan pemindaian QR Code.
* **Hardware-Accelerated Screen Recording:** Perekaman layar desktop (termasuk dukungan Wayland ScreenCast Portal + PipeWire) dan Android menggunakan VA-API, NVENC, QuickSync, atau VideoToolbox.
* **Live Telemetry & Interactive Debugging:**
  * Virtualized Console Logs & Failed Network Requests (`4xx`/`5xx`) dengan **Edit & Resend Request** (bypass CORS atau via konteks browser).
  * **Point-and-Click DOM Inspector** dengan pelacakan DOM Diff dan Reset Element.
  * **Screenshot Annotator** (panah, kotak, teks, blur/sensor data sensitif) dengan salin langsung ke clipboard native.
* **Mode Portable (`./data/`):** Mendukung penyimpanan portabel tanpa instalasi sistem.

---

## Panduan Instalasi Lintas OS

### 1. Windows (Windows 10 / 11 x64)
* **Installer:** Jalankan `TraceSnap-1.0.0-amd64-installer.exe` dan ikuti wizard instalasi.
* **Mode Portable:** Ekstrak `TraceSnap-1.0.0-windows-portable.zip`, lalu aktifkan opsi **Mode Portable (`./data`)** di menu **Settings** (atau buat folder `data` di sebelah `TraceSnap.exe`).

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
* **Dependensi Opsional Sistem (jika tidak memakai paket bundel)**: `android-tools` (adb), `scrcpy`, `ffmpeg`, serta `wl-clipboard` (Wayland) atau `xclip` (X11)

### 3. macOS (Apple Silicon & Intel)
* Buka berkas `TraceSnap-1.0.0-beta.1.dmg` dan seret `TraceSnap.app` ke folder Applications.
* Karena rilis awal menggunakan *ad-hoc* code signing, hapus atribut karantina Gatekeeper sebelum membuka aplikasi pertama kali:  
  ```bash
  xattr -cr /Applications/TraceSnap.app
  ```
* Jalankan **TraceSnap** dari Launchpad atau folder Applications.

## Membangun dari Kode Sumber (Development) 
Pastikan Go 1.27+, Node.js 22+, dan Wails CLI v2 sudah terpasang:
```bash
# 1. Instal dependensi frontend
cd frontend && npm install && cd ..

# 2. Jalankan mode pengembangan
wails dev

# 3. Build binary produksi
wails build
```

## Lisensi & Atribusi Pihak Ketiga
Kode sumber TraceSnap dilisensikan di bawah lisensi MIT. Informasi kepatuhan lisensi komponen eksternal (ADB, `scrcpy`, dan FFmpeg) tercantum pada berkas [THIRD_PARTY_LICENSES.md](./THIRD_PARTY_LICENSES.md).