import { describe, expect, it } from "vitest";
import { displayOrder } from "@/utils/listingOrder";

const item = (name: string, size = 1, isDir = false) =>
  ({ name, size, isDir, extension: "", modified: "" }) as ResourceItem;
const names = (items: ResourceItem[]) => items.map((i) => i.name);

describe("displayOrder", () => {
  const sent = [item("c"), item("a10"), item("z", 1, true), item("a2")];

  it("sorts like the listing, folders first, whatever the server sent", () => {
    expect(names(displayOrder(sent, { by: "name", asc: true }, null))).toEqual([
      "z",
      "a2",
      "a10",
      "c",
    ]);
    expect(names(displayOrder(sent, { by: "name", asc: false }, null))).toEqual(
      ["z", "c", "a10", "a2"]
    );
  });

  it("breaks ties with the second criterion and leaves the input alone", () => {
    const items = [item("b", 5), item("a", 5), item("c", 1)];
    expect(
      names(
        displayOrder(
          items,
          { by: "size", asc: false },
          { by: "name", asc: true }
        )
      )
    ).toEqual(["a", "b", "c"]);
    expect(names(items)).toEqual(["b", "a", "c"]);
  });
});
