export interface Rect {
  left: number;
  top: number;
  width: number;
  height: number;
}

/** Kotak konten media di dalam box dengan object-fit: contain (untuk posisi overlay teks). */
export function containRect(boxW: number, boxH: number, mediaW: number, mediaH: number): Rect {
  if (boxW <= 0 || boxH <= 0 || mediaW <= 0 || mediaH <= 0) return { left: 0, top: 0, width: boxW, height: boxH };
  const scale = Math.min(boxW / mediaW, boxH / mediaH);
  const width = mediaW * scale;
  const height = mediaH * scale;
  return { left: (boxW - width) / 2, top: (boxH - height) / 2, width, height };
}

/** m:ss.s */
export function formatTime(sec: number): string {
  const tenths = Math.round(Math.max(0, sec) * 10);
  const m = Math.floor(tenths / 600);
  const rest = (tenths - m * 600) / 10;
  return `${m}:${rest.toFixed(1).padStart(4, "0")}`;
}

/** Menerima "75", "1:15", "1:15.5". */
export function parseTimeInput(text: string): number | null {
  const m = /^(?:(\d+):)?(\d+(?:\.\d+)?)$/.exec(text.trim());
  if (!m) return null;
  const secs = Number(m[2]);
  if (m[1] !== undefined && secs >= 60) return null;
  return (m[1] ? Number(m[1]) * 60 : 0) + secs;
}

const RULER_STEPS = [0.5, 1, 2, 5, 10, 15, 30, 60, 120, 300, 600];

export function rulerStep(totalSec: number, widthPx: number): number {
  const pxPerSec = widthPx / Math.max(totalSec, 0.001);
  return RULER_STEPS.find((s) => s * pxPerSec >= 60) ?? RULER_STEPS[RULER_STEPS.length - 1];
}

/** Hitung jumlah thumbnail filmstrip adaptif sesuai rasio video & lebar track timeline. */
export function filmstripCount(
  mediaW: number,
  mediaH: number,
  durationSec: number,
  trackWidthPx = 680,
  trackHeightPx = 64,
): number {
  if (durationSec <= 0) return 8;
  const aspect = mediaW > 0 && mediaH > 0 ? mediaW / mediaH : 16 / 9;
  const tileW = Math.min(Math.max(Math.round(trackHeightPx * aspect), 32), 104);
  const byTrack = Math.round(Math.max(trackWidthPx, 320) / tileW);
  return Math.min(Math.max(byTrack, 8), 24);
}
