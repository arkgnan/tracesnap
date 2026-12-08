import { describe, expect, it } from "vitest";
import { containRect, filmstripCount, formatTime, parseTimeInput, rulerStep } from "./geometry";

describe("geometry", () => {
  it("containRect letterboxes like object-fit: contain", () => {
    const r = containRect(1000, 1000, 1920, 1080);
    expect(r.left).toBeCloseTo(0);
    expect(r.top).toBeCloseTo(218.75);
    expect(r.width).toBeCloseTo(1000);
    expect(r.height).toBeCloseTo(562.5);
    expect(containRect(0, 100, 1920, 1080)).toEqual({ left: 0, top: 0, width: 0, height: 100 });
  });

  it("formatTime", () => {
    expect(formatTime(5)).toBe("0:05.0");
    expect(formatTime(75.2)).toBe("1:15.2");
    expect(formatTime(59.97)).toBe("1:00.0");
    expect(formatTime(-3)).toBe("0:00.0");
  });

  it("parseTimeInput", () => {
    expect(parseTimeInput("75")).toBe(75);
    expect(parseTimeInput("1:15")).toBe(75);
    expect(parseTimeInput(" 1:15.5 ")).toBe(75.5);
    expect(parseTimeInput("1:75")).toBeNull();
    expect(parseTimeInput("abc")).toBeNull();
    expect(parseTimeInput("")).toBeNull();
    expect(parseTimeInput("-3")).toBeNull();
  });

  it("rulerStep keeps labels >= 60px apart", () => {
    expect(rulerStep(60, 600)).toBe(10);
    expect(rulerStep(5, 1000)).toBe(0.5);
    expect(rulerStep(3600, 600)).toBe(600);
  });

  it("filmstripCount adapts to portrait mobile vs landscape desktop", () => {
    expect(filmstripCount(1080, 2400, 8.6)).toBeGreaterThanOrEqual(18);
    const desk = filmstripCount(1920, 1080, 15);
    expect(desk).toBeGreaterThanOrEqual(8);
    expect(desk).toBeLessThanOrEqual(12);
    expect(filmstripCount(0, 0, 0)).toBe(8);
  });
});
