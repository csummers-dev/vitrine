import { describe, expect, it } from "vitest";
import { ref } from "vue";
import { mediaKey, useStableMediaUrl } from "@/composables/useStableMediaUrl";

const at = (path: string, token: string, extra = "") =>
  `http://x/api/raw/${path}?inline=true&auth=${token}${extra}`;

describe("mediaKey", () => {
  it("ignores only the token", () => {
    expect(mediaKey(at("a.mp4", "one"))).toBe(mediaKey(at("a.mp4", "two")));
    expect(mediaKey(at("a.mp4", "one"))).not.toBe(mediaKey(at("b.mp4", "one")));
    expect(mediaKey(at("a.mp3", "one", "&k=1"))).not.toBe(
      mediaKey(at("a.mp3", "one", "&k=2"))
    );
    expect(mediaKey("http://x/a?auth=t")).toBe("http://x/a");
    expect(mediaKey("")).toBe("");
  });
});

describe("useStableMediaUrl", () => {
  it("keeps its URL when only the token is renewed", () => {
    const src = ref(at("a.mp4", "one"));
    const { url } = useStableMediaUrl(() => src.value);
    expect(url.value).toBe(at("a.mp4", "one"));
    src.value = at("a.mp4", "two");
    expect(url.value).toBe(at("a.mp4", "one"));
  });

  it("follows a different file, with its current token", () => {
    const src = ref(at("a.mp4", "one"));
    const { url } = useStableMediaUrl(() => src.value);
    expect(url.value).toContain("a.mp4");
    src.value = at("b.mp4", "two");
    expect(url.value).toBe(at("b.mp4", "two"));
  });

  it("switches to the current token on refresh, once", () => {
    const src = ref(at("a.mp4", "one"));
    const { url, refresh } = useStableMediaUrl(() => src.value);
    expect(url.value).toBe(at("a.mp4", "one"));
    expect(refresh()).toBe(false);
    src.value = at("a.mp4", "two");
    expect(refresh()).toBe(true);
    expect(url.value).toBe(at("a.mp4", "two"));
    expect(refresh()).toBe(false);
    src.value = at("a.mp4", "three");
    expect(url.value).toBe(at("a.mp4", "two"));
  });

  it("clears when there is no file", () => {
    const src = ref(at("a.mp4", "one"));
    const { url } = useStableMediaUrl(() => src.value);
    expect(url.value).not.toBe("");
    src.value = "";
    expect(url.value).toBe("");
  });
});
