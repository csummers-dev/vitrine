import { test, expect, row } from "./support/test";
import type { Page } from "@playwright/test";

// 4.0.2: small things that looked wrong on screen.

const when = "2026-09-01T10:00:00.000Z";

// Where the parts of one tile are, from its top.
const parts = (page: Page, name: string) =>
  row(page, name).evaluate((tile) => {
    type Box = {
      getBoundingClientRect(): { top: number; bottom: number; height: number };
    };
    const at = (el: Box | null) => {
      const r = el!.getBoundingClientRect();
      const top = tile.getBoundingClientRect().top;
      return { top: r.top - top, bottom: r.bottom - top, height: r.height };
    };
    const range = tile.ownerDocument.createRange();
    range.selectNodeContents(tile.querySelector(".item__name-text")!);
    return {
      tile: at(tile).height,
      name: at(tile.querySelector(".item__name-text")),
      text: at(range),
      size: at(tile.querySelector(".item__meta")),
    };
  });

test("Icons: a name on two lines stays clear of the size @mobile", async ({
  app,
  fake,
}) => {
  const name = "Lighthouse walk (2025).txt";
  fake.fs.set(`/Documents/${name}`, {
    isDir: false,
    content: "x",
    modified: when,
  });
  fake.preferences["view.mode.byFolder"] = { "/files/Documents": "mosaic" };
  await app.goto("/files/Documents/");
  await expect(row(app, name)).toBeVisible();

  const p = await parts(app, name);
  expect(p.name.height).toBeGreaterThan(25); // two lines, or this proves nothing
  expect(p.size.top).toBeGreaterThanOrEqual(p.name.bottom);
  expect(p.size.bottom).toBeLessThanOrEqual(p.tile);
});

test("Icons: three across on a phone @mobile", async ({
  app,
  fake,
  isMobile,
}) => {
  test.skip(!isMobile, "The phone layout");
  for (const n of [1, 2, 3, 4])
    fake.fs.set(`/Documents/Folder ${n}`, { isDir: true, modified: when });
  await app.setViewportSize({ width: 360, height: 740 });
  await app.goto("/files/Documents/");
  await app
    .getByRole("radiogroup", { name: "View" })
    .getByRole("radio", { name: "Icons" })
    .click();
  const tops = async () => {
    const boxes = await app
      .locator(".listing-section")
      .first()
      .locator(".item")
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().top));
    return boxes.filter((t) => t === boxes[0]).length;
  };
  await expect.poll(tops).toBe(3);
});

test("Gallery: the name and the size don't touch", async ({ app, fake }) => {
  fake.preferences["view.mode.byFolder"] = { "/files": "mosaic gallery" };
  await app.goto("/files/");
  await expect(row(app, "readme.md")).toBeVisible();
  const p = await parts(app, "readme.md");
  expect(p.size.top).toBeGreaterThanOrEqual(p.text.bottom);
});

test("Gallery: a caption over a cover is as light as over a photo", async ({
  app,
  fake,
}) => {
  fake.realPreviews = true;
  fake.fs.set("/Documents/novel.epub", {
    isDir: false,
    content: "x",
    modified: when,
  });
  fake.preferences["view.mode.byFolder"] = {
    "/files/Documents": "mosaic gallery",
  };
  const png =
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8/5+hHgAHggJ/PchI7wAAAABJRU5ErkJggg==";
  await app.route("**/api/preview/thumb/**", (r) =>
    r.fulfill({ contentType: "image/png", body: Buffer.from(png, "base64") })
  );
  await app.goto("/files/Documents/");
  const tile = row(app, "novel.epub");
  await expect(tile.locator("img")).toBeVisible();
  await expect(tile.locator(".item__name-text")).toHaveCSS(
    "color",
    "rgb(255, 255, 255)"
  );
});

test("Markdown lists have their numbers and bullets", async ({ app, fake }) => {
  fake.fs.set("/Documents/plan.md", {
    isDir: false,
    content: "1. First\n2. Second\n\n- Loose\n  - Nested\n\n* [x] Done\n",
    modified: when,
  });
  await app.goto("/files/Documents/plan.md");
  const marker = (text: string) =>
    app
      .locator(".markdown-body li", { hasText: text })
      .last()
      .evaluate(
        (li) => li.ownerDocument.defaultView!.getComputedStyle(li).listStyleType
      );
  await expect(app.locator(".markdown-body li").first()).toBeVisible();
  expect(await marker("Second")).toBe("decimal");
  expect(await marker("Loose")).toBe("disc");
  expect(await marker("Nested")).toBe("circle");
  expect(await marker("Done")).toBe("none"); // it has a checkbox

  // The button is lit when the source shows, not when it doesn't.
  const raw = app.getByRole("button", { name: "Raw source" });
  await expect(raw).toHaveAttribute("aria-pressed", "false");
  await raw.click();
  await expect(raw).toHaveAttribute("aria-pressed", "true");
  await expect(app.getByText("2. Second")).toBeVisible();
});

test("cancelling every upload asks in the app", async ({
  app,
  fake,
  browserName,
}) => {
  test.skip(browserName === "webkit", "Playwright can't answer its uploads");
  fake.delays["/tus/"] = 30_000;
  await app.locator("#upload-input").setInputFiles({
    name: "big.bin",
    mimeType: "application/octet-stream",
    buffer: Buffer.from("0123456789"),
  });
  const cancel = app.getByRole("button", { name: "Cancel all uploads" });
  const dialog = app.getByRole("dialog", { name: "Cancel all uploads?" });
  await cancel.click();
  await dialog.getByRole("button", { name: "Keep uploading" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(cancel).toBeVisible();

  await cancel.click();
  await dialog.getByRole("button", { name: "Cancel uploads" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(cancel).toHaveCount(0);
});
