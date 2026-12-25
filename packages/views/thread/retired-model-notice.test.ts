import { expect, test } from "bun:test";
import type { ModelCatalogEntry } from "@ton618/core";
import { retiredOfficialModel } from "./retired-model-notice";

const entry = (key: string, over: Partial<ModelCatalogEntry> = {}) => ({ key, routeId: "official", routeKind: "official", ...over }) as ModelCatalogEntry;
const OPUS = "official/anthropic/claude-opus-5-5";
const glm = entry("official/zai/glm-5.4");

test("names a model that Official doesn't offer any more", () => {
  expect(retiredOfficialModel([glm], "official", OPUS)).toBe("Claude Opus 5.5");
});

test("says nothing about a model that is there, on another route, or in a catalog that knows nothing", () => {
  expect(retiredOfficialModel([glm], "official", glm.key)).toBeUndefined();
  expect(retiredOfficialModel([glm], "subscription:claude", "claude-opus-5-5")).toBeUndefined();
  for (const models of [undefined, [], [entry("claude-opus-5-5", { routeId: "byok", routeKind: "byok" })], [{ ...glm, unavailable: true }]]) {
    expect(retiredOfficialModel(models, "official", OPUS)).toBeUndefined();
  }
});
