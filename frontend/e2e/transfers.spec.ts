import { test, expect } from "./support/test";

const job = (over: Record<string, unknown>) => ({
  id: "j1",
  kind: "copy",
  status: "running",
  name: "Akira",
  dest: "/Backup",
  toPaths: ["/Backup/Akira"],
  fromPaths: ["/Manga/Akira"],
  itemCount: 1,
  totalBytes: 1000,
  doneBytes: 400,
  fileCount: 4,
  filesDone: 1,
  currentName: "v02.cbr",
  currentTo: "/Backup/Akira/v02.cbr",
  createdAt: new Date().toISOString(),
  retryable: false,
  ...over,
});

// The panel stayed hidden for as long as a transfer ran: the server sent an
// empty finish time, which counted as finished.
for (const [what, extra] of [
  ["", {}],
  [" (older server)", { finishedAt: "0001-01-01T00:00:00Z" }],
] as const) {
  test(`shows a running transfer and cancels it${what}`, async ({
    app,
    fake,
  }) => {
    fake.jobs.push(job(extra));
    await app.reload();
    const dock = app.getByRole("region", { name: "File transfers" });
    await expect(dock).toContainText("Transferring…");
    await expect(dock).toContainText("1 in progress");
    await expect(dock.getByRole("progressbar")).toHaveAttribute(
      "aria-valuenow",
      "40"
    );
    await dock.getByRole("button", { name: "Cancel transfer" }).click();
    await expect(dock).toContainText("Transfers stopped");
    await expect(dock).toContainText("Canceled");
    // No green tick for something that didn't finish.
    await expect(dock.locator(".transfer-dock__icon")).not.toHaveClass(
      /is-done/
    );
    await dock.getByRole("button", { name: "Dismiss" }).click();
    await expect(dock).toHaveCount(0);
  });
}

test("says when a transfer failed", async ({ app, fake }) => {
  fake.jobs.push(
    job({ status: "failed", error: "no space left on device", retryable: true })
  );
  await app.reload();
  const dock = app.getByRole("region", { name: "File transfers" });
  await expect(dock).toContainText("Transfer failed");
  await expect(dock).toContainText("no space left on device");
  await expect(dock).not.toContainText("complete");
});

// Used to appear only once some other transfer was running.
test("shows a transfer that a restart interrupted", async ({ app, fake }) => {
  fake.jobs.push(job({ status: "interrupted", retryable: true }));
  await app.reload();
  const dock = app.getByRole("region", { name: "File transfers" });
  await expect(dock).toContainText("Transfers stopped");
  await expect(dock).toContainText("Interrupted — server restarted");
  await expect(
    dock.getByRole("button", { name: "Retry transfer" })
  ).toBeVisible();
});
