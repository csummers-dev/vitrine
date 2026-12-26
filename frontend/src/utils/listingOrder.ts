import { sortListing, type FolderSizeResolver } from "@/utils/secondarySort";

/**
 * A folder's items in the order the listing shows them: folders first, each
 * group sorted here rather than in the order the server sent (which differs:
 * its "ascending" by name is Z to A).
 */
export function displayOrder(
  items: ResourceItem[],
  sorting: Sorting | undefined,
  secondary: SortCriterion | null,
  folderSize?: FolderSizeResolver
): ResourceItem[] {
  const primary = {
    by: (sorting?.by ?? "name") as SortKey,
    asc: sorting?.asc ?? false,
  };
  const group = (dir: boolean) =>
    sortListing(
      items.filter((i) => i.isDir === dir),
      primary,
      secondary,
      folderSize
    );
  return [...group(true), ...group(false)];
}
