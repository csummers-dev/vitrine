/**
 * The viewers, each a download of its own (video.js, pdf.js …). Pressing a file
 * starts its viewer's download, so it's there by the time the file opens.
 */
import { isComic } from "@/utils/archive";

export const viewers = {
  preview: () => import("@/views/files/Preview.vue"),
  video: () => import("@/components/files/VideoViewer.vue"),
  audio: () => import("@/components/files/AudioViewer.vue"),
  pdf: () => import("@/components/files/PdfViewer.vue"),
  epub: () => import("@/components/files/EpubViewer.vue"),
  comic: () => import("@/components/files/ComicViewer.vue"),
  text: () => import("@/components/files/TextViewer.vue"),
  csv: () => import("@/components/files/CsvViewer.vue"),
};

export function viewerFor(
  name: string,
  type?: string
): keyof typeof viewers | null {
  const lower = name.toLowerCase();
  if (lower.endsWith(".epub")) return "epub";
  if (lower.endsWith(".csv")) return "csv";
  if (isComic(lower)) return "comic";
  switch (type) {
    case "video":
    case "audio":
    case "pdf":
    case "text":
      return type;
    case "textImmutable":
      return "text";
    default:
      return null;
  }
}

const ignore = () => {
  /* offline, or a new version is out: opening the file will say so */
};

export function preloadViewer(name: string, type?: string): void {
  viewers.preview().catch(ignore);
  const which = viewerFor(name, type);
  if (which) viewers[which]().catch(ignore);
}

/** Have the part every file needs ready before the first one is opened. */
export function preloadPreviewWhenIdle(): void {
  const load = () => void viewers.preview().catch(ignore);
  if ("requestIdleCallback" in window)
    window.requestIdleCallback(load, { timeout: 5000 });
  else setTimeout(load, 2000);
}
