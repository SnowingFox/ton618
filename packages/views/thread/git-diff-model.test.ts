import { expect, test } from "bun:test";
import { splitFilePath } from "./git-diff-model";

test("a new folder has a name", () => {
  expect(splitFilePath("dev/")).toEqual({ dir: "", name: "dev/" });
  expect(splitFilePath("a/dev/")).toEqual({ dir: "a/", name: "dev/" });
  expect(splitFilePath("a/说明 b.md")).toEqual({ dir: "a/", name: "说明 b.md" });
  expect(splitFilePath("a.md")).toEqual({ dir: "", name: "a.md" });
});
