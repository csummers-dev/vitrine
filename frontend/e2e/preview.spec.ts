import { test, expect, row } from "./support/test";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

test("opens a text file in the previewer", async ({ app }) => {
  await row(app, "Documents").dblclick();
  await row(app, "notes.txt").dblclick();
  await expect(app).toHaveURL(/\/files\/Documents\/notes\.txt$/);
  await expect(app.getByText("hello from notes")).toBeVisible();
});

// The picture of a HEIC is the server's JPEG conversion, which carries no
// EXIF; the camera details come from the original file instead.
test("shows a HEIC photo's camera details", async ({ app, fake }) => {
  fake.putBinary(
    "/Photos/iphone.heic",
    readFileSync(
      fileURLToPath(new URL("./fixtures/iphone.heic", import.meta.url))
    )
  );
  await app.goto("/files/Photos/iphone.heic");
  await expect(app.getByText("Apple iPhone 15 Pro")).toBeVisible();
});

// The server sends a folder in its own order (by name, "ascending" is Z to A);
// next and previous have to follow the one on screen.
test("next and previous follow the listing's order", async ({ app, fake }) => {
  for (const n of ["c", "a", "b"])
    fake.changeOnDisk(`/Photos/${n}.jpg`, "not really a jpeg");
  fake.reverseListings = true;
  await app.goto("/files/Photos/"); // the root may have been listed already
  await row(app, "a.jpg").dblclick();
  await expect(app).toHaveURL(/a\.jpg$/);

  const next = app.getByRole("button", { name: "Next file" });
  const previous = app.getByRole("button", { name: "Previous file" });
  await expect(previous).toBeDisabled();
  await next.click();
  await expect(app).toHaveURL(/b\.jpg$/);

  // The arrow keys do the same for pictures, and stop at the ends.
  await app.keyboard.press("ArrowRight");
  await expect(app).toHaveURL(/c\.jpg$/);
  await expect(next).toBeDisabled();
  await app.keyboard.press("ArrowRight");
  await app.keyboard.press("ArrowLeft");
  await expect(app).toHaveURL(/b\.jpg$/);

  // Opened from a link, without having seen the folder.
  await app.goto("/files/Photos/b.jpg");
  await next.click();
  await expect(app).toHaveURL(/c\.jpg$/);
});
