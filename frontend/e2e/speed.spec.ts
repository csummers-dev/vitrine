import { test, expect, row } from "./support/test";

// 4.0.1: what the interface does so that a slow disk isn't felt. Each test
// slows the server down and checks the wait isn't passed on.

const when = "2026-09-01T10:00:00.000Z";

test("a folder opened before shows at once, then catches up", async ({
  app,
  fake,
}) => {
  await row(app, "Documents").dblclick();
  await expect(row(app, "notes.txt")).toBeVisible();
  await app.goBack();
  await expect(row(app, "readme.md")).toBeVisible();

  // Meanwhile a file arrives and another goes, and the disk falls asleep.
  fake.fs.set("/Documents/new.txt", {
    isDir: false,
    content: "x",
    modified: when,
  });
  fake.fs.delete("/Documents/notes.txt");
  fake.delays["/resources/Documents"] = 2500;
  // A drawing is timed one frame after its rows appear: let the last one be.
  await app.evaluate(
    `new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r))))`
  );
  await app.evaluate(`performance.clearMeasures()`);

  await row(app, "Documents").dblclick();
  await expect(row(app, "notes.txt")).toBeVisible({ timeout: 1200 });
  await expect(app.locator(".listing-skeleton")).toHaveCount(0);
  // Drawing it is timed like any other folder (bigfolder.spec reads this).
  const timed = `performance.getEntriesByName("vitrine:listing-render").length`;
  await expect.poll(() => app.evaluate(timed), { timeout: 1000 }).toBe(1);
  // A selection made on the old rows survives the new ones.
  await row(app, "Reports").click();

  await expect(row(app, "new.txt")).toBeVisible();
  await expect(row(app, "notes.txt")).toHaveCount(0);
  await expect(row(app, "Reports")).toHaveAttribute("aria-selected", "true");
});

test("a folder deleted since says so", async ({ app, fake }) => {
  await row(app, "Documents").dblclick();
  await expect(row(app, "notes.txt")).toBeVisible();
  await app.goBack();
  await expect(row(app, "readme.md")).toBeVisible();
  for (const p of [...fake.fs.keys()])
    if (p.startsWith("/Documents")) fake.fs.delete(p);

  await row(app, "Documents").dblclick();
  await expect(app.getByTestId("listing-error")).toBeVisible();
});

test("slow folder sizes don't hold up opening a folder", async ({
  app,
  fake,
}) => {
  fake.fs.set("/Shows", { isDir: true, modified: when });
  for (let i = 10; i < 30; i++)
    fake.fs.set(`/Shows/Show ${i}`, { isDir: true, modified: when });
  fake.delays["/folder-size/Shows"] = 20_000; // no answer during the test
  await app.goto("/files/Shows/");
  await expect(row(app, "Show 10")).toBeVisible();
  await app.waitForTimeout(500);

  const asked = () =>
    fake.calls
      .filter((c) => c.path.startsWith("/folder-size/Shows/Show"))
      .map((c) => decodeURIComponent(c.path));
  // Two at a time, of the browser's six connections. (A row laid out again
  // starts over, so a few more than two may have been asked for by now.)
  const before = asked();
  expect(before.length).toBeLessThan(6);

  await row(app, "Show 10").dblclick();
  await expect(app).toHaveURL(/Show%2010\/$/);
  await app.waitForTimeout(1500);
  // The rest of the folder left behind is never asked for.
  const later = asked().slice(before.length);
  expect(later.filter((p) => !p.includes("Show 10"))).toEqual([]);
  await app.unrouteAll({ behavior: "ignoreErrors" });
});

test("pressing a folder already asks for it, once", async ({ app, fake }) => {
  const asked = () =>
    fake.calls.filter((c) => c.path === "/resources/Documents/").length;
  fake.delays["/resources/Documents"] = 400;
  await row(app, "Documents").hover();
  await app.mouse.down();
  await expect.poll(asked).toBe(1);
  await app.mouse.up();
  await app.mouse.down({ clickCount: 2 });
  await app.mouse.up({ clickCount: 2 });
  await expect(row(app, "notes.txt")).toBeVisible();
  expect(asked()).toBe(1);
});
