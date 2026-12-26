import { describe, it, expect, vi, beforeEach } from "vitest";

vi.mock("@/api", () => ({ files: { fetch: vi.fn() } }));

import { files as api } from "@/api";
import {
  clearListings,
  fetchListing,
  fetchListingEarly,
  keepListing,
  recallListing,
  sameListing,
} from "@/utils/listingCache";

const listing = (names: string[], extra: Partial<Resource> = {}): Resource =>
  ({
    isDir: true,
    sorting: { by: "name", asc: true },
    items: names.map((name) => ({ name, size: 1, modified: "m", type: "" })),
    ...extra,
  }) as unknown as Resource;

const signal = new AbortController().signal;
const settle = () => new Promise((r) => setTimeout(r));

beforeEach(() => {
  clearListings();
  vi.mocked(api.fetch).mockReset();
});

describe("listingCache", () => {
  it("gives a folder back however its address is written", () => {
    keepListing("/files/My%20Films/", listing(["a"]));
    expect(recallListing("/files/My Films")?.items[0].name).toBe("a");
    expect(recallListing("/files/Other/")).toBeNull();
  });

  it("hands out copies", () => {
    keepListing("/files/A/", listing(["a"]));
    recallListing("/files/A/")!.items[0].name = "changed";
    expect(recallListing("/files/A/")!.items[0].name).toBe("a");
  });

  it("keeps folders only, and only the latest", () => {
    keepListing("/files/a.txt", listing([], { isDir: false }));
    expect(recallListing("/files/a.txt")).toBeNull();
    for (let i = 0; i < 45; i++) keepListing(`/files/${i}/`, listing(["a"]));
    expect(recallListing("/files/4/")).toBeNull();
    expect(recallListing("/files/5/")).not.toBeNull();
  });

  it("doesn't hoard huge folders", () => {
    const many = Array.from({ length: 15_000 }, (_, i) => `f${i}`);
    keepListing("/files/A/", listing(many));
    keepListing("/files/B/", listing(many));
    expect(recallListing("/files/A/")).toBeNull();
    expect(recallListing("/files/B/")).not.toBeNull();
  });

  it("asks once for a folder that is pressed, then opened", async () => {
    vi.mocked(api.fetch).mockResolvedValue(listing(["a"]));
    fetchListingEarly("/files/A/");
    fetchListingEarly("/files/A/");
    const res = await fetchListing("/files/A/", signal);
    expect(res.items[0].name).toBe("a");
    expect(api.fetch).toHaveBeenCalledTimes(1);
    await settle();
    expect(recallListing("/files/A/")).not.toBeNull();
  });

  it("asks again when the early request failed", async () => {
    vi.mocked(api.fetch)
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce(listing(["a"]));
    fetchListingEarly("/files/A/");
    expect((await fetchListing("/files/A/", signal)).items).toHaveLength(1);
  });

  it("keeps nothing that arrives after signing out", async () => {
    vi.mocked(api.fetch).mockResolvedValue(listing(["a"]));
    fetchListingEarly("/files/A/");
    clearListings();
    await settle();
    expect(recallListing("/files/A/")).toBeNull();
  });

  it("tells when a folder changed", () => {
    const a = listing(["a", "b"]);
    expect(sameListing(a, listing(["a", "b"]))).toBe(true);
    expect(sameListing(a, listing(["b", "a"]))).toBe(false);
    expect(sameListing(a, listing(["a"]))).toBe(false);
    const grown = listing(["a", "b"]);
    grown.items[1].size = 2;
    expect(sameListing(a, grown)).toBe(false);
  });
});
