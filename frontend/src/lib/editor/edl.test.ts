import { describe, expect, it } from "vitest";
import {
  addOverlay,
  clampOverlays,
  createInitialState,
  deleteSegment,
  isIdentity,
  locate,
  moveOverlay,
  moveSegment,
  predictExportMode,
  setSpeed,
  snapToKeyframe,
  splitAt,
  toVirtual,
  totalDuration,
  trimSegment,
  updateOverlay,
  type EditState,
} from "./edl";

const ranges = (s: EditState) => s.segments.map((x) => [x.srcStart, x.srcEnd, x.speed]);
const KEYS = Array.from({ length: 30 }, (_, i) => i * 2); // GOP 2 detik

describe("issue #2 example workflow", () => {
  it("cut at 0:20 & 0:30, delete middle, 2x first segment", () => {
    let s = createInitialState(60);
    s = splitAt(s, 20);
    s = splitAt(s, 30);
    expect(ranges(s)).toEqual([[0, 20, 1], [20, 30, 1], [30, 60, 1]]);

    s = deleteSegment(s, s.segments[1].id);
    expect(totalDuration(s)).toBeCloseTo(50);
    expect(locate(s, 21)!.srcTime).toBeCloseTo(31); // 0:31 tampil di 0:21

    s = setSpeed(s, s.segments[0].id, 2);
    expect(totalDuration(s)).toBeCloseTo(40);
    expect(locate(s, 5)!.srcTime).toBeCloseTo(10);
    expect(locate(s, 10)!.index).toBe(1);
  });

  it("moves first half after second half", () => {
    let s = splitAt(createInitialState(30), 15);
    s = moveSegment(s, 0, 1);
    expect(ranges(s)).toEqual([[15, 30, 1], [0, 15, 1]]);
    expect(locate(s, 16)!.srcTime).toBeCloseTo(1);
  });
});

describe("time mapping", () => {
  it("boundary belongs to next segment, total maps to last end", () => {
    const s = splitAt(createInitialState(10), 4);
    expect(locate(s, 4)!.index).toBe(1);
    expect(locate(s, 10)!.srcTime).toBeCloseTo(10);
    expect(locate(s, 99)!.srcTime).toBeCloseTo(10);
    expect(locate(s, -5)!.srcTime).toBeCloseTo(0);
  });

  it("toVirtual is inverse of locate", () => {
    let s = splitAt(createInitialState(20), 8);
    s = setSpeed(s, s.segments[1].id, 4);
    const loc = locate(s, 10)!;
    expect(toVirtual(s, loc.index, loc.srcTime)).toBeCloseTo(10);
  });
});

describe("guards", () => {
  it("split near an edge is a no-op (same reference)", () => {
    const s = createInitialState(10);
    expect(splitAt(s, 0.05)).toBe(s);
    expect(splitAt(s, 9.95)).toBe(s);
  });

  it("cannot delete the last segment", () => {
    const s = createInitialState(10);
    expect(deleteSegment(s, s.segments[0].id)).toBe(s);
  });

  it("rejects unknown speed", () => {
    const s = createInitialState(10);
    expect(setSpeed(s, s.segments[0].id, 3)).toBe(s);
  });

  it("snap moves cut to nearby keyframe only", () => {
    expect(snapToKeyframe(20.2, KEYS)).toBe(20);
    expect(snapToKeyframe(21, KEYS)).toBe(21);
    const s = splitAt(createInitialState(60), 20.1, KEYS, true);
    expect(s.segments[0].srcEnd).toBe(20);
  });
});

describe("trim", () => {
  it("shrinks and can re-expand only up to neighbours", () => {
    let s = splitAt(splitAt(createInitialState(60), 20), 30);
    s = deleteSegment(s, s.segments[1].id); // [0,20] [30,60]
    const first = s.segments[0].id;
    s = trimSegment(s, first, "end", 35, 60);
    expect(s.segments[0].srcEnd).toBe(30); // tidak boleh tumpang tindih [30,60]
    s = trimSegment(s, first, "start", 5, 60);
    expect(s.segments[0].srcStart).toBe(5);
    s = trimSegment(s, first, "start", 29.99, 60);
    expect(s.segments[0].srcStart).toBeCloseTo(29.9); // minimal 0.1 s
  });
});

describe("overlays", () => {
  it("adds at playhead with default length and clamps on shrink", () => {
    let s = addOverlay(createInitialState(60), 45, "hello", "t1");
    expect(s.overlays[0]).toMatchObject({ start: 45, end: 48, text: "hello" });
    s = addOverlay(s, 35, "two", "t2");
    s = setSpeed(s, s.segments[0].id, 1.5); // total 40
    expect(s.overlays.map((o) => o.id)).toEqual(["t2"]);
    expect(s.overlays[0].end).toBeCloseTo(38);
  });

  it("update clamps position and time", () => {
    let s = addOverlay(createInitialState(10), 1, "x", "t1");
    s = updateOverlay(s, "t1", { x: 2, y: -1, end: 50 });
    expect(s.overlays[0]).toMatchObject({ x: 1, y: 0, end: 10 });
  });

  it("move keeps duration and stays inside timeline", () => {
    let s = addOverlay(createInitialState(10), 1, "x", "t1"); // [1,4]
    s = moveOverlay(s, "t1", 9);
    expect(s.overlays[0].start).toBeCloseTo(7);
    expect(s.overlays[0].end).toBeCloseTo(10);
  });

  it("clampOverlays drops overlays starting after the end", () => {
    const s: EditState = {
      segments: [{ id: "a", srcStart: 0, srcEnd: 5, speed: 1 }],
      overlays: [{ id: "o", start: 6, end: 8, x: 0, y: 0, text: "t", color: "#fff", bgColor: "#000", fontScale: 0.05 }],
    };
    expect(clampOverlays(s).overlays).toHaveLength(0);
  });
});

describe("export mode prediction (mirrors Go ChooseExportMode)", () => {
  it("covers identity, copy and reencode", () => {
    const base = createInitialState(60);
    expect(isIdentity(base, 60)).toBe(true);
    expect(predictExportMode(base, 60, KEYS)).toBe("identity");

    const cut = splitAt(base, 20, KEYS, true);
    expect(predictExportMode(cut, 60, KEYS)).toBe("copy");
    expect(predictExportMode(splitAt(base, 21), 60, KEYS)).toBe("reencode");
    expect(predictExportMode(setSpeed(cut, cut.segments[0].id, 2), 60, KEYS)).toBe("reencode");
    expect(predictExportMode(addOverlay(base, 1, "t"), 60, KEYS)).toBe("reencode");
  });
});
