import { computed, ref, type ComputedRef } from "vue";

/**
 * A media URL without its `auth` token: what the URL points at. Two URLs with
 * the same key are the same file.
 */
export function mediaKey(url: string): string {
  const q = url.indexOf("?");
  if (q < 0) return url;
  const params = new URLSearchParams(url.slice(q + 1));
  params.delete("auth");
  const rest = params.toString();
  return rest ? `${url.slice(0, q)}?${rest}` : url.slice(0, q);
}

/**
 * Media URLs carry the session token, because `<video>`, `<audio>` and `<img>`
 * can't send headers. The token is renewed often: any saved preference does it,
 * and opening a file saves one (Recent). A viewer bound straight to such a URL
 * starts over each time, so bind it to `url` instead: it only changes when the
 * file does.
 *
 * A token lasts two hours, so something that plays for longer outlives the one
 * it started with. On a load error, `refresh()` switches to the current token;
 * it returns false when that wouldn't change anything.
 */
export function useStableMediaUrl(source: () => string): {
  url: ComputedRef<string>;
  refresh: () => boolean;
} {
  const wanted = ref(0);
  let applied = 0;
  const url = computed<string>((old) => {
    const next = source();
    const forced = wanted.value !== applied;
    applied = wanted.value;
    if (!forced && old && mediaKey(old) === mediaKey(next)) return old;
    return next;
  });
  const refresh = () => {
    if (url.value === source()) return false;
    wanted.value++;
    return true;
  };
  return { url, refresh };
}
