import { describe, it, expect, vi, beforeEach } from "vitest";

vi.mock("@/api/files", () => ({ folderSize: vi.fn() }));

import { folderSize } from "@/api/files";
import { useFolderSizes } from "@/composables/useFolderSizes";

beforeEach(() => {
  useFolderSizes().clear();
  vi.clearAllMocks();
});

describe("useFolderSizes", () => {
  it("fetches once and caches by path + mtime", async () => {
    vi.mocked(folderSize).mockResolvedValue({ size: 42, computedAt: "" });
    const fs = useFolderSizes();

    expect(fs.cached("/a", "m1")).toBeUndefined();
    await fs.ensure("/a", "m1");
    expect(fs.cached("/a", "m1")).toBe(42);

    await fs.ensure("/a", "m1"); // already cached → no second request
    expect(folderSize).toHaveBeenCalledTimes(1);
  });

  it("re-fetches when the folder's mtime key changes", async () => {
    vi.mocked(folderSize)
      .mockResolvedValueOnce({ size: 10, computedAt: "" })
      .mockResolvedValueOnce({ size: 20, computedAt: "" });
    const fs = useFolderSizes();

    await fs.ensure("/a", "m1");
    await fs.ensure("/a", "m2");

    expect(fs.cached("/a", "m1")).toBe(10);
    expect(fs.cached("/a", "m2")).toBe(20);
    expect(folderSize).toHaveBeenCalledTimes(2);
  });

  it("swallows errors — an out-of-scope / non-dir folder stays unfetched", async () => {
    vi.mocked(folderSize).mockRejectedValue(new Error("403"));
    const fs = useFolderSizes();

    await fs.ensure("/x", "m"); // must not throw
    expect(fs.cached("/x", "m")).toBeUndefined();
  });

  it("runs two at a time, so sizes never hold every connection", async () => {
    const answers: (() => void)[] = [];
    vi.mocked(folderSize).mockImplementation(
      () =>
        new Promise((resolve) =>
          answers.push(() => resolve({ size: 1, computedAt: "" }))
        )
    );
    const fs = useFolderSizes();
    const all = fs.ensureMany(
      ["/a", "/b", "/c", "/d"].map((path) => ({ path, mod: "m" }))
    );
    expect(folderSize).toHaveBeenCalledTimes(2);
    while (answers.length) {
      answers.shift()!();
      await new Promise((r) => setTimeout(r));
    }
    await all;
    expect(folderSize).toHaveBeenCalledTimes(4);
    expect(fs.cached("/d", "m")).toBe(1);
  });

  it("drops what nobody looks at any more", async () => {
    const signals: AbortSignal[] = [];
    vi.mocked(folderSize).mockImplementation((_path, signal) => {
      signals.push(signal!);
      return new Promise((_, reject) =>
        signal!.addEventListener("abort", () => reject(new Error("aborted")))
      );
    });
    const fs = useFolderSizes();
    const left = new AbortController();
    const other = new AbortController();
    void fs.ensure("/a", "m", left.signal);
    void fs.ensure("/b", "m", left.signal);
    void fs.ensure("/b", "m", other.signal); // also open in the details pane
    void fs.ensure("/c", "m", left.signal); // still waiting for its turn

    left.abort();
    await new Promise((r) => setTimeout(r));
    expect(signals.map((s) => s.aborted)).toEqual([true, false]);
    expect(folderSize).toHaveBeenCalledTimes(2); // /c was never asked for

    // The room it leaves is used, and a dropped folder can be asked for again.
    vi.mocked(folderSize).mockResolvedValue({ size: 5, computedAt: "" });
    await fs.ensure("/a", "m");
    expect(fs.cached("/a", "m")).toBe(5);
  });
});
