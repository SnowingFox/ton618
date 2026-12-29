import type { DiffFileSummary } from "@ton618/core";
import { parseUnifiedDiff, type LineChangeKind } from "@ton618/ui";

/**
 * Extract 1-indexed new-file line change markers (`add` vs `modify`) from a
 * unified diff so the file viewer highlights modified regions in its gutter.
 */
export function extractFileLineChanges(
  diff: DiffFileSummary | undefined,
): Map<number, LineChangeKind> {
  const changes = new Map<number, LineChangeKind>();
  if (!diff?.patch) return changes;

  const lines = parseUnifiedDiff(diff.patch);
  let i = 0;
  while (i < lines.length) {
    const cur = lines[i];
    if (!cur) break;
    if (cur.type === "del") {
      let delCount = 0;
      while (i < lines.length && lines[i]?.type === "del") {
        delCount += 1;
        i += 1;
      }
      let paired = 0;
      while (i < lines.length && lines[i]?.type === "add") {
        const addLine = lines[i]!;
        if (addLine.newLine !== undefined) {
          changes.set(addLine.newLine, paired < delCount ? "modify" : "add");
        }
        paired += 1;
        i += 1;
      }
      continue;
    }
    if (cur.type === "add" && cur.newLine !== undefined) {
      changes.set(cur.newLine, "add");
    }
    i += 1;
  }
  return changes;
}
