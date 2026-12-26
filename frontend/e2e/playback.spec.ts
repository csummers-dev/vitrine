import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import type { Page } from "@playwright/test";
import { test, expect, row } from "./support/test";
import type { FakeServer } from "./support/fakeServer";

// Opening a file saves it to Recent, which renews the session token, which is
// part of every media URL. A player used to be rebuilt each time: a video
// crashed the whole app, a track went back to the start.

test.skip(
  ({ browserName }) => browserName !== "chromium",
  "the test clips' codecs aren't in every engine's Linux build"
);

const fixture = (name: string) =>
  readFileSync(fileURLToPath(new URL(`./fixtures/${name}`, import.meta.url)));

/** How often the app has renewed its token. */
const renewals = (fake: FakeServer) =>
  fake.calls.filter((c) => c.path === "/renew").length;

/** Any answer from the server tells the app to renew. A search asks for one
 *  without leaving the file. */
const renewToken = async (app: Page, fake: FakeServer) => {
  const before = renewals(fake);
  await app.keyboard.press("ControlOrMeta+k");
  const palette = app.getByRole("dialog", { name: "Command palette" });
  await palette.getByRole("combobox").fill("notes");
  await expect.poll(() => renewals(fake)).toBeGreaterThan(before);
  await app.keyboard.press("Escape");
  await expect(palette).toHaveCount(0);
};

/** What the tests use of an HTMLMediaElement (no DOM types in e2e). */
interface Media {
  currentTime: number;
  paused: boolean;
  currentSrc: string;
  readyState: number;
  muted: boolean;
  play(): Promise<void>;
  dispatchEvent(e: Event): boolean;
}

const media = (app: Page, tag: "video" | "audio") =>
  app.locator(tag).evaluate((el) => {
    const m = el as unknown as Media;
    return { at: m.currentTime, paused: m.paused, src: m.currentSrc };
  });

for (const [tag, file, source] of [
  ["video", "clip.webm", "clip.webm"],
  ["audio", "tone.mp3", "tone.mp3"],
] as const) {
  test.describe(`${tag} playback`, () => {
    test.beforeEach(async ({ app, fake }) => {
      fake.putBinary(`/Documents/${file}`, fixture(source));
      await row(app, "Documents").dblclick();
      await row(app, file).dblclick();
      await expect
        .poll(() =>
          app.locator(tag).evaluate((el) => (el as unknown as Media).readyState)
        )
        .toBeGreaterThan(1);
    });

    const play = async (app: Page) => {
      await app.locator(tag).evaluate((el) => {
        const m = el as unknown as Media;
        m.muted = true;
        m.currentTime = 5;
        return m.play();
      });
      await expect
        .poll(async () => (await media(app, tag)).at)
        .toBeGreaterThan(5.2);
    };

    test("goes on when the session token is renewed", async ({ app, fake }) => {
      await play(app);
      const src = (await media(app, tag)).src;
      await renewToken(app, fake);

      const now = await media(app, tag);
      expect(now.src).toBe(src);
      expect(now.paused).toBe(false);
      expect(now.at).toBeGreaterThan(5);
    });

    // Longer than a token lasts: the player gets a 401 and has to go on with
    // the current token, from the same place.
    test("goes on after its token has expired", async ({ app, fake }) => {
      await play(app);
      const src = (await media(app, tag)).src;
      await renewToken(app, fake);
      fake.expireMediaTokens();
      // What the browser does when a later part of the file answers 401.
      await app.locator(tag).evaluate((el) => {
        (el as unknown as Media).dispatchEvent(new Event("error"));
      });
      await expect.poll(async () => (await media(app, tag)).src).not.toBe(src);
      await expect
        .poll(async () => {
          const m = await media(app, tag);
          return m.paused ? 0 : m.at;
        })
        .toBeGreaterThan(5);
    });

    test("closes back to the folder", async ({ app }) => {
      await app.keyboard.press("Escape");
      await expect(row(app, "notes.txt")).toBeVisible();
      await expect(app).toHaveURL(/\/files\/Documents\/$/);
    });
  });
}

test("arrow keys skip through a video", async ({ app, fake }) => {
  fake.putBinary("/Documents/clip.webm", fixture("clip.webm"));
  await app.goto("/files/Documents/clip.webm");
  const at = async () => (await media(app, "video")).at;
  await expect(app.getByText("160 × 90")).toBeVisible(); // it has loaded
  await app.keyboard.press("ArrowRight");
  await expect.poll(at).toBeCloseTo(5, 0);
  await app.keyboard.press("ArrowRight");
  await expect.poll(at).toBeCloseTo(10, 0);
  await app.keyboard.press("ArrowLeft");
  await expect.poll(at).toBeCloseTo(5, 0);

  // The track details line up in rows, label beside value.
  const label = await app
    .getByText("Resolution", { exact: true })
    .boundingBox();
  const value = await app.getByText("160 × 90").boundingBox();
  expect(Math.abs(label!.y - value!.y)).toBeLessThan(4);
  expect(value!.x).toBeGreaterThan(label!.x + label!.width);
});
