import { describe, it, expect } from "vitest";
import { fileIcon, fileIconColor } from "@/utils/fileIcon";

describe("fileIcon", () => {
  it("returns the folder glyph for directories (ignores name/type)", () => {
    expect(fileIcon({ isDir: true })).toBe("folder");
    expect(fileIcon({ isDir: true, name: "x.zip", type: "image" })).toBe(
      "folder"
    );
  });

  it("maps known extensions, case-insensitively", () => {
    expect(fileIcon({ name: "data.csv" })).toBe("sheet");
    expect(fileIcon({ name: "notes.md" })).toBe("file-pen-line");
    expect(fileIcon({ name: "main.go" })).toBe("code");
    expect(fileIcon({ name: "novel.epub" })).toBe("book-open");
    expect(fileIcon({ name: "ARCHIVE.ZIP" })).toBe("file-archive");
  });

  it("maps every supported archive extension to file-archive", () => {
    for (const name of [
      "a.zip",
      "a.7z",
      "a.rar",
      "a.tar",
      "a.tgz",
      "a.gz",
      "a.bz2",
      "a.xz",
      "a.zst",
      "a.cab",
    ]) {
      expect(fileIcon({ name }), name).toBe("file-archive");
    }
  });

  it("prefers the extension over the type", () => {
    // .go is a code ext; type says image — extension wins.
    expect(fileIcon({ name: "main.go", type: "image" })).toBe("code");
  });

  it("falls back to the type when the extension is unknown", () => {
    expect(fileIcon({ name: "clip.unknownext", type: "video" })).toBe("video");
    expect(fileIcon({ name: "noextension", type: "text" })).toBe("file-text");
    expect(fileIcon({ type: "invalid_link" })).toBe("unlink");
  });

  it("falls back to the generic file glyph when nothing matches", () => {
    expect(fileIcon({})).toBe("file");
    expect(fileIcon({ name: "mystery.qqq" })).toBe("file");
    expect(fileIcon({ name: "mystery.qqq", type: "blob" })).toBe("file");
  });

  it("goes by the extension when the type is only blob (search results)", () => {
    expect(fileIcon({ name: "bay.jpg", type: "blob" })).toBe("image");
    expect(fileIcon({ name: "film.mkv", type: "blob" })).toBe("video");
    expect(fileIconColor({ name: "song.flac", type: "blob" })).toBe(
      "kind-audio"
    );
    expect(fileIcon({ type: "somethingelse" })).toBe("file");
  });

  it("infers the media type from the extension when no type is given", () => {
    // Name-only callers (Trash, search hits, recents) have no server `type`;
    // these media extensions live in the type table, not the ext table.
    expect(fileIcon({ name: "IHYPH.jpg" })).toBe("image");
    expect(fileIcon({ name: "photo.PNG" })).toBe("image");
    expect(fileIcon({ name: "07 TV OFF.m4a" })).toBe("music");
    expect(fileIcon({ name: "song.mp3" })).toBe("music");
    expect(fileIcon({ name: "clip.mp4" })).toBe("video");
    expect(fileIcon({ name: "movie.mkv" })).toBe("video");
    expect(fileIcon({ name: "doc.pdf" })).toBe("file-text");
  });

  it("keeps ext-table entries winning over inferred media types", () => {
    // .ts is TypeScript in the ext table, NOT an MPEG transport stream.
    expect(fileIcon({ name: "main.ts" })).toBe("code");
  });
});

describe("fileIconColor", () => {
  it("returns the folder color for directories", () => {
    expect(fileIconColor({ isDir: true })).toBe(
      "bg-[var(--color-accent)] text-[var(--color-on-accent)]"
    );
  });

  it("colors archives with the archive kind", () => {
    // backup.tar.gz resolves on the trailing .gz, which is also an archive ext.
    for (const name of [
      "a.zip",
      "a.7z",
      "a.rar",
      "a.tar",
      "a.tgz",
      "backup.tar.gz",
    ]) {
      expect(fileIconColor({ name }), name).toBe("kind-archive");
    }
  });

  it("uses the type color when the extension is unknown", () => {
    expect(fileIconColor({ name: "x.unknownext", type: "image" })).toBe(
      "kind-image"
    );
  });

  it("colors media files by their inferred type when no type is given", () => {
    expect(fileIconColor({ name: "IHYPH.jpg" })).toBe("kind-image");
    expect(fileIconColor({ name: "07 TV OFF.m4a" })).toBe("kind-audio");
    expect(fileIconColor({ name: "clip.mp4" })).toBe("kind-video");
    expect(fileIconColor({ name: "doc.pdf" })).toBe("kind-pdf");
  });

  it("falls back to the default color when nothing matches", () => {
    expect(fileIconColor({})).toBe("kind-other");
    expect(fileIconColor({ name: "mystery.qqq" })).toBe("kind-other");
  });
});
