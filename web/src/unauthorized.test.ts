import { describe, expect, it } from "vitest";
import { BOOT_QUIET_MS, shouldAnnounceUnauthorized } from "./unauthorized";

const boot = 1_796_000_000_000;

describe("shouldAnnounceUnauthorized", () => {
  it("stays quiet during the boot window", () => {
    expect(shouldAnnounceUnauthorized({ paired: true, routeName: "chat", bootedAt: boot, now: boot + 1_200 })).toBe(
      false,
    );
    expect(
      shouldAnnounceUnauthorized({ paired: true, routeName: "chat", bootedAt: boot, now: boot + BOOT_QUIET_MS - 1 }),
    ).toBe(false);
  });

  it("announces a 401 after the boot window", () => {
    expect(
      shouldAnnounceUnauthorized({ paired: true, routeName: "chat", bootedAt: boot, now: boot + BOOT_QUIET_MS }),
    ).toBe(true);
  });

  it("stays quiet while the route is pair", () => {
    expect(
      shouldAnnounceUnauthorized({ paired: true, routeName: "pair", bootedAt: boot, now: boot + 60_000 }),
    ).toBe(false);
  });

  it("stays quiet when the device is already unpaired", () => {
    expect(
      shouldAnnounceUnauthorized({ paired: false, routeName: "store", bootedAt: boot, now: boot + 60_000 }),
    ).toBe(false);
  });
});
