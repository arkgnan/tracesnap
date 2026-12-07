// Model Edit Decision List (EDL) non-destruktif untuk editor video. Semua fungsi murni:
// mengembalikan state baru, atau state yang SAMA (referensi identik) bila operasi tidak berlaku.

export interface Segment {
  id: string;
  srcStart: number;
  srcEnd: number;
  speed: number;
}

export interface TextOverlay {
  id: string;
  start: number; // detik, timeline output
  end: number;
  x: number; // 0..1, pojok kiri-atas relatif frame video
  y: number;
  text: string;
  color: string;
  bgColor: string; // "transparent" = tanpa kotak latar
  fontScale: number; // tinggi font relatif tinggi video
}

export interface EditState {
  segments: Segment[];
  overlays: TextOverlay[];
}

export type ExportModeHint = "identity" | "copy" | "reencode";

export const SPEED_PRESETS = [1, 1.5, 2, 4] as const;
export const MIN_SEGMENT_SEC = 0.1;
export const DEFAULT_OVERLAY_SEC = 3;
export const KEYFRAME_TOLERANCE = 0.02; // HARUS sama dengan keyframeToleranceS di Go
export const IDENTITY_END_TOLERANCE = 0.05;
export const SNAP_WINDOW_SEC = 0.25;
const EPS = 1e-6;

let idCounter = 0;
export function newId(prefix: string): string {
  idCounter += 1;
  return `${prefix}-${Date.now().toString(36)}-${idCounter}`;
}

const clamp = (v: number, lo: number, hi: number) => Math.min(Math.max(v, lo), hi);

export function createInitialState(durationSec: number): EditState {
  return { segments: [{ id: "seg-0", srcStart: 0, srcEnd: durationSec, speed: 1 }], overlays: [] };
}

export function segmentDuration(s: Segment): number {
  return (s.srcEnd - s.srcStart) / s.speed;
}

export function totalDuration(state: EditState): number {
  return state.segments.reduce((acc, s) => acc + segmentDuration(s), 0);
}

export function segmentStarts(state: EditState): number[] {
  const out: number[] = [];
  let acc = 0;
  for (const s of state.segments) {
    out.push(acc);
    acc += segmentDuration(s);
  }
  return out;
}

export interface Location {
  index: number;
  segment: Segment;
  virtualStart: number;
  srcTime: number;
}

/** Memetakan waktu timeline output (virtual) ke segmen + waktu file sumber. */
export function locate(state: EditState, virtualT: number): Location | null {
  const segs = state.segments;
  if (segs.length === 0) return null;
  const t = clamp(virtualT, 0, totalDuration(state));
  let acc = 0;
  for (let i = 0; i < segs.length; i++) {
    const s = segs[i];
    const d = segmentDuration(s);
    if (t < acc + d - EPS || i === segs.length - 1) {
      const local = clamp(t - acc, 0, d);
      return { index: i, segment: s, virtualStart: acc, srcTime: s.srcStart + local * s.speed };
    }
    acc += d;
  }
  return null;
}

export function toVirtual(state: EditState, index: number, srcTime: number): number {
  const s = state.segments[index];
  if (!s) return 0;
  const starts = segmentStarts(state);
  return starts[index] + (clamp(srcTime, s.srcStart, s.srcEnd) - s.srcStart) / s.speed;
}

export function snapToKeyframe(srcTime: number, keyframes: number[], window = SNAP_WINDOW_SEC): number {
  let best = srcTime;
  let bestDist = window + EPS;
  for (const k of keyframes) {
    const d = Math.abs(k - srcTime);
    if (d < bestDist) {
      best = k;
      bestDist = d;
    }
  }
  return best;
}

export function splitAt(state: EditState, virtualT: number, keyframes: number[] = [], snap = false): EditState {
  const loc = locate(state, virtualT);
  if (!loc) return state;
  const s = loc.segment;
  const cut = snap ? snapToKeyframe(loc.srcTime, keyframes) : loc.srcTime;
  if (cut - s.srcStart < MIN_SEGMENT_SEC || s.srcEnd - cut < MIN_SEGMENT_SEC) return state;
  const segments = [...state.segments];
  segments.splice(loc.index, 1, { ...s, srcEnd: cut }, { ...s, id: newId("seg"), srcStart: cut });
  return { ...state, segments };
}

export function deleteSegment(state: EditState, id: string): EditState {
  if (state.segments.length <= 1) return state;
  const segments = state.segments.filter((s) => s.id !== id);
  if (segments.length === state.segments.length) return state;
  return clampOverlays({ ...state, segments });
}

export function moveSegment(state: EditState, from: number, to: number): EditState {
  const n = state.segments.length;
  if (from === to || from < 0 || from >= n || to < 0 || to >= n) return state;
  const segments = [...state.segments];
  const [moved] = segments.splice(from, 1);
  segments.splice(to, 0, moved);
  return { ...state, segments };
}

export function setSpeed(state: EditState, id: string, speed: number): EditState {
  if (!(SPEED_PRESETS as readonly number[]).includes(speed)) return state;
  let changed = false;
  const segments = state.segments.map((s) => {
    if (s.id !== id || s.speed === speed) return s;
    changed = true;
    return { ...s, speed };
  });
  return changed ? clampOverlays({ ...state, segments }) : state;
}

/** Batas trim: tidak boleh menimpa rentang sumber milik segmen lain. */
export function trimBounds(state: EditState, id: string, sourceDuration: number): { min: number; max: number } | null {
  const s = state.segments.find((x) => x.id === id);
  if (!s) return null;
  let lo = 0;
  let hi = sourceDuration;
  for (const o of state.segments) {
    if (o.id === id) continue;
    if (o.srcEnd <= s.srcStart + EPS) lo = Math.max(lo, o.srcEnd);
    if (o.srcStart >= s.srcEnd - EPS) hi = Math.min(hi, o.srcStart);
  }
  return { min: lo, max: hi };
}

export function trimSegment(
  state: EditState,
  id: string,
  edge: "start" | "end",
  srcTime: number,
  sourceDuration: number,
): EditState {
  const b = trimBounds(state, id, sourceDuration);
  if (!b) return state;
  const segments = state.segments.map((s) => {
    if (s.id !== id) return s;
    if (edge === "start") return { ...s, srcStart: clamp(srcTime, b.min, s.srcEnd - MIN_SEGMENT_SEC) };
    return { ...s, srcEnd: clamp(srcTime, s.srcStart + MIN_SEGMENT_SEC, b.max) };
  });
  return clampOverlays({ ...state, segments });
}

export function clampOverlays(state: EditState): EditState {
  const total = totalDuration(state);
  const overlays = state.overlays
    .filter((o) => o.start < total - EPS)
    .map((o) => (o.end > total ? { ...o, end: total } : o));
  return { ...state, overlays };
}

export function addOverlay(state: EditState, atVirtual: number, text: string, id = newId("txt")): EditState {
  const total = totalDuration(state);
  const start = clamp(atVirtual, 0, Math.max(0, total - MIN_SEGMENT_SEC));
  const overlay: TextOverlay = {
    id,
    start,
    end: Math.min(total, start + DEFAULT_OVERLAY_SEC),
    x: 0.05,
    y: 0.08,
    text,
    color: "#FFFFFF",
    bgColor: "#0F172A",
    fontScale: 0.045,
  };
  return { ...state, overlays: [...state.overlays, overlay] };
}

export function updateOverlay(state: EditState, id: string, patch: Partial<Omit<TextOverlay, "id">>): EditState {
  const total = totalDuration(state);
  let changed = false;
  const overlays = state.overlays.map((o) => {
    if (o.id !== id) return o;
    changed = true;
    const n = { ...o, ...patch };
    n.x = clamp(n.x, 0, 1);
    n.y = clamp(n.y, 0, 1);
    n.start = clamp(n.start, 0, Math.max(0, total - MIN_SEGMENT_SEC));
    n.end = clamp(n.end, n.start + MIN_SEGMENT_SEC, total);
    return n;
  });
  return changed ? { ...state, overlays } : state;
}

export function moveOverlay(state: EditState, id: string, newStart: number): EditState {
  const o = state.overlays.find((x) => x.id === id);
  if (!o) return state;
  const len = o.end - o.start;
  const start = clamp(newStart, 0, Math.max(0, totalDuration(state) - len));
  return updateOverlay(state, id, { start, end: start + len });
}

export function removeOverlay(state: EditState, id: string): EditState {
  const overlays = state.overlays.filter((o) => o.id !== id);
  return overlays.length === state.overlays.length ? state : { ...state, overlays };
}

export function isIdentity(state: EditState, sourceDuration: number): boolean {
  if (state.overlays.length > 0 || state.segments.length !== 1) return false;
  const s = state.segments[0];
  return s.speed === 1 && s.srcStart <= KEYFRAME_TOLERANCE && s.srcEnd >= sourceDuration - IDENTITY_END_TOLERANCE;
}

export function isKeyframeAligned(t: number, keyframes: number[]): boolean {
  if (t <= KEYFRAME_TOLERANCE) return true;
  return keyframes.some((k) => Math.abs(k - t) <= KEYFRAME_TOLERANCE);
}

/** HARUS identik dengan ChooseExportMode di internal/media/editor.go. */
export function predictExportMode(state: EditState, sourceDuration: number, keyframes: number[]): ExportModeHint {
  if (isIdentity(state, sourceDuration)) return "identity";
  if (state.overlays.length > 0) return "reencode";
  return state.segments.every((s) => s.speed === 1 && isKeyframeAligned(s.srcStart, keyframes)) ? "copy" : "reencode";
}
