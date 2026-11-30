import { describe, expect, it } from "vitest";
import { relativeTime, toMillis } from "./text";

describe("toMillis", () => {
  it("reads a seconds stamp as seconds", () => {
    expect(toMillis(1_796_000_000)).toBe(1_796_000_000_000);
  });

  it("leaves a millisecond stamp alone", () => {
    expect(toMillis(1_796_000_000_123)).toBe(1_796_000_000_123);
  });
});

describe("relativeTime", () => {
  it("formats a seconds stamp by its distance", () => {
    const hours = Math.floor((Date.now() - 3 * 3_600_000) / 1000);
    expect(relativeTime(hours)).toBe("3h ago");
  });

  it("gives the same answer for the same instant in milliseconds", () => {
    const ms = Date.now() - 3 * 3_600_000;
    expect(relativeTime(ms)).toBe(relativeTime(Math.floor(ms / 1000)));
  });

  it("keeps a fresh timestamp at just now", () => {
    expect(relativeTime(Math.floor(Date.now() / 1000))).toBe("just now");
    expect(relativeTime(Date.now())).toBe("just now");
  });

  it("dates an old seconds stamp instead of showing 1970", () => {
    const seconds = 1_600_000_000;
    expect(relativeTime(seconds)).toBe(new Date(seconds * 1000).toLocaleDateString());
    expect(relativeTime(seconds)).not.toBe(new Date(seconds).toLocaleDateString());
  });
});
