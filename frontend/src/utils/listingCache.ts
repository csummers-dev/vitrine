/**
 * The folders opened lately, so that going back to one shows it at once. The
 * listing is always fetched again behind it (Files.vue): this only fills the
 * wait, which on a sleeping or busy disk can be seconds.
 *
 * In memory only, and emptied on sign-out.
 */
import { files as api } from "@/api";
import { dirFromFilesUrl } from "@/composables/listing/useLiveListing";

const MAX_LISTINGS = 40;
const MAX_ITEMS = 20_000;

/** Oldest first: a Map keeps insertion order. */
const kept = new Map<string, Resource>();
/** Listings asked for as a folder was pressed, not answered yet. */
const early = new Map<string, Promise<Resource>>();

/** A copy, so that changes on screen don't reach the kept listing. */
const copy = (res: Resource): Resource => ({
  ...res,
  items: res.items.map((item) => ({ ...item })),
});

export function keepListing(url: string, res: Resource): void {
  const key = dirFromFilesUrl(url);
  if (key === null) return;
  kept.delete(key);
  if (!res.isDir) return;
  kept.set(key, copy(res));
  let total = 0;
  for (const r of kept.values()) total += r.items.length;
  for (const [k, r] of kept) {
    if (kept.size <= MAX_LISTINGS && total <= MAX_ITEMS) break;
    kept.delete(k);
    total -= r.items.length;
  }
}

export function recallListing(url: string): Resource | null {
  const key = dirFromFilesUrl(url);
  const res = key === null ? undefined : kept.get(key);
  return res ? copy(res) : null;
}

export function forgetListing(url: string): void {
  const key = dirFromFilesUrl(url);
  if (key !== null) kept.delete(key);
}

export function clearListings(): void {
  kept.clear();
  early.clear();
}

/** Ask for a folder as it's pressed: a double click takes a few tenths of a
 *  second, which is often all the server needs. */
export function fetchListingEarly(url: string): void {
  const key = dirFromFilesUrl(url);
  if (key === null || early.has(key) || kept.has(key)) return;
  const asked = api.fetch(url);
  early.set(key, asked);
  asked
    .then((res) => {
      if (early.get(key) === asked) keepListing(url, res);
    })
    .catch(() => {
      /* opening the folder asks again, and shows what's wrong */
    })
    .finally(() => {
      if (early.get(key) === asked) early.delete(key);
    });
}

/** Fetch a folder or file, joining a request already made for it. */
export async function fetchListing(
  url: string,
  signal: AbortSignal
): Promise<Resource> {
  const key = dirFromFilesUrl(url);
  const asked = key === null ? undefined : early.get(key);
  if (asked) {
    try {
      return copy(await asked);
    } catch {
      /* ask again below */
    }
  }
  return api.fetch(url, signal);
}

/** Whether two listings of a folder would look the same. */
export function sameListing(a: Resource, b: Resource): boolean {
  if (a.items.length !== b.items.length) return false;
  if (a.sorting?.by !== b.sorting?.by || a.sorting?.asc !== b.sorting?.asc)
    return false;
  return a.items.every((x, i) => {
    const y = b.items[i];
    return (
      x.name === y.name &&
      x.size === y.size &&
      x.modified === y.modified &&
      x.type === y.type &&
      x.isDir === y.isDir &&
      x.isSymlink === y.isSymlink &&
      x.mode === y.mode
    );
  });
}
