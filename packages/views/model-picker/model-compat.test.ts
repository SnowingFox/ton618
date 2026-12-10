import { describe, expect, test } from "bun:test";
import type { ModelCatalogEntry } from "@ton618/core";
import {
  filterCompatibleModels,
  findModelEntry,
  isModelCompatible,
  pickCompatibleModel,
} from "./model-compat";

function entry(
  partial: Partial<ModelCatalogEntry> &
    Pick<ModelCatalogEntry, "key" | "routeId" | "harnesses">,
): ModelCatalogEntry {
  return {
    id: `${partial.key}@${partial.routeId}`,
    name: partial.key,
    provider: "anthropic",
    routeKind: "magpie",
    routeLabel: partial.routeId,
    contextWindow: 200_000,
    efforts: ["low", "medium", "high"],
    ...partial,
  } as ModelCatalogEntry;
}

const claudeSub = entry({
  key: "claude-opus-5-5",
  name: "Claude Opus 5.5",
  routeId: "subscription:claude",
  routeKind: "subscription",
  harnesses: ["claude-code", "opencode"],
  featured: true,
});
const claudeMagpie = entry({
  key: "auto/claude-opus-5-5",
  name: "Claude Opus 5.5",
  routeId: "magpie",
  harnesses: ["claude-code", "opencode"],
  featured: true,
});
const deepseek = entry({
  key: "cursor/deepseek-v41-flash-1017",
  name: "DeepSeek V4.1 Flash",
  provider: "deepseek",
  routeId: "magpie",
  harnesses: ["claude-code", "opencode"],
});
const gptMagpie = entry({
  key: "auto/gpt-6.2-astra",
  name: "GPT-6.2 Astra",
  provider: "openai",
  routeId: "magpie",
  harnesses: ["codex", "opencode"],
  featured: true,
});
const gptSub = entry({
  key: "gpt-6.2-astra",
  name: "GPT-6.2 Astra",
  provider: "openai",
  routeId: "subscription:codex",
  routeKind: "subscription",
  harnesses: ["codex", "opencode"],
  featured: true,
});
const gptSol = entry({
  key: "gpt-6.2-sol",
  name: "GPT-6.2 Sol",
  provider: "openai",
  routeId: "subscription:codex",
  routeKind: "subscription",
  harnesses: ["codex", "opencode"],
});
const noHarness = entry({
  key: "legacy",
  routeId: "magpie",
  harnesses: [],
  featured: true,
});

const catalog = [
  claudeMagpie,
  deepseek,
  gptMagpie,
  claudeSub,
  gptSub,
  gptSol,
  noHarness,
];

describe("isModelCompatible", () => {
  test("is strict about the harness list", () => {
    expect(isModelCompatible(deepseek, "codex")).toBe(false);
    expect(isModelCompatible(deepseek, "claude-code")).toBe(true);
    expect(isModelCompatible(noHarness, "codex")).toBe(false);
    expect(isModelCompatible({ harnesses: undefined as never }, "codex")).toBe(
      false,
    );
  });

  test("filterCompatibleModels never falls back to the full catalog", () => {
    expect(filterCompatibleModels(catalog, "codex").map((m) => m.key)).toEqual([
      "auto/gpt-6.2-astra",
      "gpt-6.2-astra",
      "gpt-6.2-sol",
    ]);
    expect(filterCompatibleModels([deepseek], "codex")).toEqual([]);
  });
});

describe("pickCompatibleModel", () => {
  test("keeps the current model when it is compatible", () => {
    expect(
      pickCompatibleModel(catalog, "opencode", {
        modelKey: deepseek.key,
        routeId: "magpie",
      }),
    ).toBe(deepseek);
  });

  test("never returns a non-OpenAI model for codex", () => {
    const pick = pickCompatibleModel(catalog, "codex", {
      modelKey: deepseek.key,
      routeId: "magpie",
    });
    expect(pick?.provider).toBe("openai");
    expect(pick?.harnesses).toContain("codex");
  });

  test("prefers the same key on another route", () => {
    const other = entry({
      key: "gpt-6.2-sol",
      name: "GPT-6.2 Sol",
      routeId: "magpie",
      harnesses: ["opencode"],
    });
    expect(
      pickCompatibleModel([other, ...catalog], "codex", {
        modelKey: "gpt-6.2-sol",
        routeId: "magpie",
      }),
    ).toBe(gptSol);
  });

  test("falls back to the same model name on another route", () => {
    const opencodeOnly = entry({
      key: "openrouter/gpt-6.2-astra",
      name: "GPT-6.2 Astra",
      routeId: "openrouter",
      harnesses: ["opencode"],
    });
    expect(
      pickCompatibleModel([opencodeOnly, ...catalog], "codex", {
        modelKey: opencodeOnly.key,
        routeId: "openrouter",
      })?.name,
    ).toBe("GPT-6.2 Astra");
  });

  test("uses favorites before featured", () => {
    expect(
      pickCompatibleModel(
        catalog,
        "codex",
        { modelKey: deepseek.key, routeId: "magpie" },
        [
          { modelKey: deepseek.key, routeId: "magpie" },
          { modelKey: gptSol.key, routeId: gptSol.routeId },
        ],
      ),
    ).toBe(gptSol);
  });

  test("featured on the current route / route kind wins over other featured", () => {
    // Claude subscription → Codex: stay on a subscription route.
    expect(
      pickCompatibleModel(catalog, "codex", {
        modelKey: claudeSub.key,
        routeId: claudeSub.routeId,
      }),
    ).toBe(gptSub);
    // Claude via Magpie → Codex: stay on Magpie.
    expect(
      pickCompatibleModel(catalog, "codex", {
        modelKey: claudeMagpie.key,
        routeId: "magpie",
      }),
    ).toBe(gptMagpie);
  });

  test("falls back to first compatible, or undefined when none", () => {
    expect(pickCompatibleModel([deepseek, gptSol], "codex")).toBe(gptSol);
    expect(pickCompatibleModel([deepseek], "codex")).toBeUndefined();
    expect(pickCompatibleModel([], "claude-code")).toBeUndefined();
  });
});

describe("findModelEntry", () => {
  test("matches key + route, then key", () => {
    expect(findModelEntry(catalog, "gpt-6.2-astra", "subscription:codex")).toBe(
      gptSub,
    );
    expect(findModelEntry(catalog, "gpt-6.2-astra", "nope")).toBe(gptSub);
    expect(findModelEntry(catalog, "", "magpie")).toBeUndefined();
  });
});
