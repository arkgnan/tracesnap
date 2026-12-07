import { describe, expect, it } from "vitest";
import { HISTORY_LIMIT, commit, initHistory, redo, undo } from "./history";

describe("history", () => {
  it("undo/redo round trip and commit clears redo", () => {
    let h = initHistory(1);
    h = commit(h, 2);
    h = commit(h, 3);
    h = undo(h);
    expect(h.present).toBe(2);
    h = redo(h);
    expect(h.present).toBe(3);
    h = undo(h);
    h = commit(h, 9);
    expect(h.future).toEqual([]);
    expect(redo(h)).toBe(h);
  });

  it("ignores no-op commits and empty undo", () => {
    const h = initHistory("a");
    expect(commit(h, "a")).toBe(h);
    expect(undo(h)).toBe(h);
  });

  it("caps past length", () => {
    let h = initHistory(0);
    for (let i = 1; i <= HISTORY_LIMIT + 10; i++) h = commit(h, i);
    expect(h.past.length).toBe(HISTORY_LIMIT);
  });
});
