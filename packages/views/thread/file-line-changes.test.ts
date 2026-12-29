import { expect, test } from "bun:test";
import { extractFileLineChanges } from "./file-line-changes";

test("extractFileLineChanges distinguishes modified vs pure added lines", () => {
  const patch = [
    "@@ -1,4 +1,5 @@",
    " line 1",
    "-old line 2",
    "+new line 2",
    "+added line 3",
    " line 4",
    "+pure add at 5",
  ].join("\n");

  const map = extractFileLineChanges({
    path: "demo.ts",
    status: "modified",
    additions: 3,
    deletions: 1,
    patch,
  });

  expect(map.get(1)).toBeUndefined();
  expect(map.get(2)).toBe("modify");
  expect(map.get(3)).toBe("add");
  expect(map.get(4)).toBeUndefined();
  expect(map.get(5)).toBe("add");
});
