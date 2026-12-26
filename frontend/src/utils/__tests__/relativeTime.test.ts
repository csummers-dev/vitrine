import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import dayjs from "dayjs";
import relativeTime from "dayjs/plugin/relativeTime";
import { shortWhen, timeAgo } from "@/utils/relativeTime";

// The app extends dayjs with relativeTime in main.ts; tests run in isolation,
// so extend here too (extend is idempotent).
dayjs.extend(relativeTime);

describe("timeAgo", () => {
  it("frames a past timestamp as '… ago'", () => {
    const past = dayjs().subtract(5, "minute").toISOString();
    expect(timeAgo(past)).toContain("ago");
  });

  it("clamps a near-future timestamp to now (never reads as future)", () => {
    // A folder mtime a few seconds ahead of the browser clock must NOT render
    // as "in a few seconds".
    const soon = dayjs().add(8, "second").toISOString();
    const out = timeAgo(soon);
    expect(out).not.toContain("in ");
    expect(out).toContain("ago");
  });

  it("clamps a far-future timestamp to now as well", () => {
    const later = dayjs().add(3, "day").toISOString();
    const out = timeAgo(later);
    expect(out).not.toContain("in ");
    expect(out).toContain("ago");
  });
});

describe("shortWhen", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 11, 25, 15, 0, 0));
  });
  afterEach(() => vi.useRealTimers());
  const ago = (n: number, unit: "second" | "minute" | "hour") =>
    shortWhen(dayjs().subtract(n, unit));

  it("is exact within the last hour", () => {
    expect(ago(20, "second")).toBe("Just now");
    expect(ago(3, "minute")).toBe("3m ago"); // used to say "1h ago"
    expect(ago(59, "minute")).toBe("59m ago");
    expect(ago(2, "hour")).toBe("2h ago");
  });
  it("counts a clock slightly ahead as now", () => {
    expect(shortWhen(dayjs().add(8, "second"))).toBe("Just now");
  });
  it("uses the date before today", () => {
    expect(shortWhen(new Date(2026, 4, 24))).toBe("May 24");
    expect(shortWhen(new Date(2025, 4, 24))).toBe("May 24, 2025");
  });
});
