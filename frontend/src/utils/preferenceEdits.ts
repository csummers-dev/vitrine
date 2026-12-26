/**
 * Preference changes made in this tab, so that a renewed session token can't
 * undo them.
 *
 * The token carries a copy of the user, preferences included, and the app
 * takes the user from it. Preferences are saved a moment after they change, so
 * a renewal around that time brings the copy from before: the change vanished
 * from the screen, and the save that followed stored the old value.
 */
interface Edit {
  /** undefined = the key was removed. */
  value: unknown;
  /** Which save included it, or null while it hasn't been saved. */
  savedIn: number | null;
}

const edits = new Map<string, Edit>();
let saves = 0;

export function recordEdit(key: string, value: unknown): void {
  edits.set(key, { value, savedIn: null });
}

/** The changes a save that starts now will include. */
export function unsavedEdits(): Edit[] {
  return [...edits.values()].filter((e) => e.savedIn === null);
}

export function markSaved(batch: Edit[]): void {
  saves++;
  for (const e of batch) e.savedIn = saves;
}

/** A save was refused: those changes are gone. */
export function dropEdits(batch: Edit[]): void {
  for (const [key, e] of edits) if (batch.includes(e)) edits.delete(key);
}

/** Note this before asking for a token, and pass it to `withEdits`. */
export function savesSoFar(): number {
  return saves;
}

/** `prefs` from a token asked for at `since`, plus what it can't know about. */
export function withEdits(
  prefs: Record<string, unknown> | undefined,
  since: number
): Record<string, unknown> {
  const out = { ...prefs };
  for (const [key, e] of edits) {
    if (e.savedIn !== null && e.savedIn <= since) continue;
    if (e.value === undefined) delete out[key];
    else out[key] = e.value;
  }
  return out;
}

/** Another user, or signed out. */
export function clearEdits(): void {
  edits.clear();
}
