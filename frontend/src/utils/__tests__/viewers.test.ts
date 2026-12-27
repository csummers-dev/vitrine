import { describe, it, expect } from "vitest";
import { viewerFor } from "@/utils/viewers";

describe("viewerFor", () => {
  it.each([
    ["Dune.EPUB", "blob", "epub"],
    ["One Piece.cbz", "blob", "comic"],
    ["data.csv", "text", "csv"],
    ["film.mkv", "video", "video"],
    ["song.flac", "audio", "audio"],
    ["paper.pdf", "pdf", "pdf"],
    ["notes.txt", "textImmutable", "text"],
    ["photo.jpg", "image", null], // part of the preview itself
    ["backup.zip", "blob", null],
  ])("%s (%s) → %s", (name, type, viewer) => {
    expect(viewerFor(name, type)).toBe(viewer);
  });
});
