import { expect, test } from "bun:test";
import type { ModelCatalogEntry } from "@ton618/core";
import { cloudModelInstead } from "../model-picker/model-compat";
import { cloudModelStep, type CloudVisit } from "./use-cloud-model";

const entry = (key: string, routeId: string, routeKind: string, more: Partial<ModelCatalogEntry> = {}) =>
  ({ key, routeId, routeKind, name: key, harnesses: ["codex", "claude-code"], efforts: [], ...more }) as unknown as ModelCatalogEntry;
const login = entry("gpt-6.3", "subscription:codex", "subscription");
const official = entry("codex/gpt-6.3", "official", "official");
const own = entry("glm", "byok-1", "byok");
const down = entry("gone", "official", "official", { unavailable: true });
const at = (m: ModelCatalogEntry) => ({ modelKey: m.key, routeId: m.routeId });

test("a sign-in is replaced by a model that runs in Cloud, any other choice stays", () => {
  const all = [login, down, official, own];
  expect(cloudModelInstead(all, "codex", at(login))).toBe(official);
  expect(cloudModelInstead(all, "codex", { modelKey: "", routeId: "" })).toBe(official);
  expect(cloudModelInstead(all, "codex", at(own))).toBeUndefined();
  expect(cloudModelInstead(all, "codex", at(down))).toBeUndefined();
  expect(cloudModelInstead([login, down], "codex", at(login))).toBeUndefined();
});

test("once per visit to Cloud; what the person picks stays; the old model comes back", () => {
  let visit: CloudVisit = { settled: false };
  let model = at(login);
  const go = (onCloud: boolean, models = [login, official, own]) => {
    // The effect runs again after its own change.
    for (let i = 0; i < 3; i++) {
      const step = cloudModelStep(visit, onCloud, models, "codex", model);
      visit = step.visit;
      model = step.change ?? model;
    }
    return model;
  };
  expect(go(false)).toEqual(at(login));
  expect(go(true, [])).toEqual(at(login)); // still loading
  expect(go(true)).toEqual(at(official));
  expect(go(false)).toEqual(at(login));
  expect(go(true)).toEqual(at(official));
  model = at(login); // their choice, also when it can't run there
  expect(go(true)).toEqual(at(login));
  model = at(own);
  expect(go(false)).toEqual(at(own));
  expect(go(true)).toEqual(at(own));
});
