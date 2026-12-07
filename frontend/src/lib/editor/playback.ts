import { locate, segmentDuration, segmentStarts, totalDuration, type EditState } from "./edl";

export interface EdlPlayer {
  play(fromVirtual: number): void;
  pause(): void;
  seek(virtualT: number): void;
  destroy(): void;
}

export interface PlayerCallbacks {
  getState: () => EditState;
  onTime: (virtualT: number) => void;
  onPlayingChange: (playing: boolean) => void;
}

/** true bila WebView kemungkinan bisa memutar MP4 H.264 (WebView2/WKWebView: ya; WebKitGTK Linux: skip agar tidak crash GStreamer). */
export function canPlayMp4(preferMjpeg = false): boolean {
  if (preferMjpeg || typeof document === "undefined") return false;
  if (typeof navigator !== "undefined" && /Linux/i.test(`${navigator.userAgent} ${navigator.platform}`)) {
    return false;
  }
  const v = document.createElement("video");
  return v.canPlayType('video/mp4; codecs="avc1.640028"') !== "" || v.canPlayType("video/mp4") !== "";
}

const END_EPS = 1 / 60;

/** Memutar MP4 asli via <video>, melompati segmen & mengatur playbackRate sesuai EDL. */
export class VideoElementPlayer implements EdlPlayer {
  private raf = 0;
  private index = 0;
  private playing = false;

  constructor(
    private video: HTMLVideoElement,
    private cb: PlayerCallbacks,
  ) {}

  seek(t: number): void {
    const loc = locate(this.cb.getState(), t);
    if (!loc) return;
    this.index = loc.index;
    this.video.currentTime = loc.srcTime;
    this.cb.onTime(t);
  }

  play(from: number): void {
    const state = this.cb.getState();
    const start = from >= totalDuration(state) - 0.05 ? 0 : from;
    const loc = locate(state, start);
    if (!loc) return;
    this.index = loc.index;
    this.video.currentTime = loc.srcTime;
    this.video.playbackRate = loc.segment.speed;
    this.playing = true;
    this.cb.onPlayingChange(true);
    void this.video.play().catch(() => this.pause());
    cancelAnimationFrame(this.raf);
    this.raf = requestAnimationFrame(this.loop);
  }

  pause(): void {
    this.playing = false;
    cancelAnimationFrame(this.raf);
    this.video.pause();
    this.cb.onPlayingChange(false);
  }

  destroy(): void {
    this.pause();
  }

  private loop = (): void => {
    if (!this.playing) return;
    // Setelah currentTime di-set, tunggu seek selesai agar nilai lama tidak memicu lompatan ganda
    // (penting saat segmen berikutnya berada LEBIH AWAL di file sumber setelah Move).
    if (this.video.seeking) {
      this.raf = requestAnimationFrame(this.loop);
      return;
    }
    const state = this.cb.getState();
    const seg = state.segments[this.index];
    if (!seg) {
      this.pause();
      return;
    }
    const cur = this.video.currentTime;
    if (cur >= seg.srcEnd - END_EPS || this.video.ended) {
      const next = state.segments[this.index + 1];
      if (!next) {
        this.cb.onTime(totalDuration(state));
        this.pause();
        return;
      }
      this.index += 1;
      this.video.currentTime = next.srcStart;
      this.video.playbackRate = next.speed;
      if (this.video.paused) void this.video.play().catch(() => this.pause());
    } else {
      const local = Math.max(0, cur - seg.srcStart) / seg.speed;
      this.cb.onTime(segmentStarts(state)[this.index] + Math.min(local, segmentDuration(seg)));
    }
    this.raf = requestAnimationFrame(this.loop);
  };
}

/** Fallback bila <video> tidak bisa memutar H.264: stream MJPEG per segmen dari server Go. */
export class MjpegPlayer implements EdlPlayer {
  private timer: ReturnType<typeof setInterval> | null = null;
  private seekTimer: ReturnType<typeof setTimeout> | null = null;
  private lastSeekAt = 0;
  private lastT = 0;

  constructor(
    private streamBase: string,
    private setSrc: (url: string) => void,
    private cb: PlayerCallbacks,
  ) {}

  seek(t: number): void {
    this.stopTimer();
    const loc = locate(this.cb.getState(), t);
    if (!loc) return;
    this.lastT = t;
    this.cb.onTime(t);
    const safeAt = Math.max(loc.segment.srcStart, Math.min(loc.srcTime, loc.segment.srcEnd - 0.08));
    const emit = () => {
      this.seekTimer = null;
      this.lastSeekAt = performance.now();
      this.setSrc(`${this.streamBase}/frame?at=${safeAt.toFixed(2)}&t=${Date.now()}`);
    };
    const elapsed = performance.now() - this.lastSeekAt;
    if (elapsed >= 60) {
      emit();
    } else {
      this.seekTimer = setTimeout(emit, 60 - elapsed);
    }
  }

  play(from: number): void {
    const state = this.cb.getState();
    const start = from >= totalDuration(state) - 0.05 ? 0 : from;
    this.cb.onPlayingChange(true);
    this.playSegmentFrom(start);
  }

  pause(): void {
    const wasPlaying = this.timer !== null;
    this.stopTimer();
    this.cb.onPlayingChange(false);
    if (wasPlaying) {
      this.lastSeekAt = 0;
      this.seek(this.lastT); // bekukan pada frame terakhir seketika
    }
  }

  destroy(): void {
    this.stopTimer();
  }

  private stopTimer(): void {
    if (this.timer) {
      clearInterval(this.timer);
      this.timer = null;
    }
    if (this.seekTimer) {
      clearTimeout(this.seekTimer);
      this.seekTimer = null;
    }
  }

  private playSegmentFrom(virtualT: number): void {
    this.stopTimer();
    const state = this.cb.getState();
    const loc = locate(state, virtualT);
    if (!loc) {
      this.pause();
      return;
    }
    const seg = loc.segment;
    const segEnd = loc.virtualStart + segmentDuration(seg);
    this.setSrc(
      `${this.streamBase}/stream?start=${loc.srcTime.toFixed(3)}&end=${seg.srcEnd.toFixed(3)}&speed=${seg.speed}&t=${Date.now()}`,
    );
    const wallStart = performance.now();
    this.timer = setInterval(() => {
      const now = virtualT + (performance.now() - wallStart) / 1000;
      if (now >= segEnd - 0.02) {
        if (loc.index >= state.segments.length - 1) {
          this.lastT = totalDuration(state);
          this.cb.onTime(this.lastT);
          this.pause();
          return;
        }
        this.playSegmentFrom(segEnd);
        return;
      }
      this.lastT = now;
      this.cb.onTime(now);
    }, 100);
  }
}
