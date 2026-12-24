import { buildPickerGroups } from "./model-picker-groups";
import { describe, expect, test } from "bun:test";
import type { ModelCatalogEntry } from "@ton618/core";
import {
  filterCompatibleModels,
  findModelEntry,
  isModelCompatible,
  isModelOffered,
  isModelSelectable,
  pickCompatibleModel,
  unpickableReason,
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

describe("unavailable routes (no connection gating)", () => {
  const officialOff = entry({
    key: "official/anthropic/claude-opus-5-5",
    name: "Claude Opus 5.5",
    routeId: "official",
    routeKind: "official",
    harnesses: ["claude-code", "opencode"],
    featured: true,
    unavailable: true,
    unavailableReason: "Official gateway not configured",
    connect: "official",
  });
  const sonnetOn = entry({
    key: "claude-sonnet-5-5",
    name: "Claude Sonnet 5.5",
    routeId: "subscription:claude",
    routeKind: "subscription",
    harnesses: ["claude-code", "opencode"],
  });

  test("every compatible entry is selectable, whatever its connection state", () => {
    expect(isModelSelectable(officialOff, "claude-code")).toBe(true);
    expect(isModelSelectable(sonnetOn, "claude-code")).toBe(true);
    expect(isModelSelectable(sonnetOn, "codex")).toBe(false);
  });

  test("the user's current model is kept even when its route can't run", () => {
    expect(
      pickCompatibleModel([officialOff, sonnetOn], "claude-code", {
        modelKey: officialOff.key,
        routeId: officialOff.routeId,
      })?.key,
    ).toBe(officialOff.key);
  });

  test("defaults prefer a runnable model over a featured unavailable one", () => {
    expect(pickCompatibleModel([officialOff, sonnetOn], "claude-code")?.key).toBe(sonnetOn.key);
    expect(
      pickCompatibleModel([officialOff, sonnetOn], "claude-code", null, [
        { modelKey: officialOff.key, routeId: officialOff.routeId },
      ] as never)?.key,
    ).toBe(sonnetOn.key);
  });

  test("with nothing runnable, the catalog default still applies (it errors at run time)", () => {
    expect(pickCompatibleModel([officialOff], "claude-code")?.key).toBe(officialOff.key);
  });
});

describe("signed-out subscriptions (TON-130)", () => {
  const codexSignedOut = entry({
    key: "gpt-6.2-astra",
    name: "GPT-6.2 Astra",
    provider: "openai",
    routeId: "subscription:codex",
    routeKind: "subscription",
    harnesses: ["codex"],
    featured: true,
    unavailable: true,
    signedOut: true,
  });
  const codexOfficial = entry({
    key: "official/gpt-6.2-astra",
    name: "GPT-6.2 Astra",
    provider: "openai",
    routeId: "official",
    routeKind: "official",
    harnesses: ["codex"],
  });

  test("a signed-out CLI subscription is not offered, unless it is the current pick", () => {
    expect(isModelOffered(codexSignedOut)).toBe(false);
    expect(isModelOffered(codexSignedOut, { modelKey: "gpt-6.2-astra", routeId: "subscription:codex" })).toBe(true);
    expect(isModelOffered(codexSignedOut, { modelKey: "other", routeId: "subscription:codex" })).toBe(false);
    expect(isModelOffered(codexOfficial)).toBe(true);
  });

  test("defaults never land on a signed-out subscription", () => {
    const pick = pickCompatibleModel([codexSignedOut, codexOfficial], "codex");
    expect(pick?.routeId).toBe("official");
    // With only the signed-out route there is nothing to offer.
    expect(pickCompatibleModel([codexSignedOut], "codex")).toBeUndefined();
    // A thread already on it keeps its model.
    expect(
      pickCompatibleModel([codexSignedOut, codexOfficial], "codex", {
        modelKey: "gpt-6.2-astra",
        routeId: "subscription:codex",
      })?.routeId,
    ).toBe("subscription:codex");
  });
});

describe("TON-144 found subscriptions", () => {
  const found = {
    key: "gpt-6.3-astra",
    routeId: "subscription:codex",
    name: "GPT-6.3 Astra",
    harnesses: ["codex", "opencode"],
    unavailable: true,
    unavailableCode: "not_connected",
    unavailableReason: "Connect OpenAI Codex in Settings > Models",
  } as unknown as ModelCatalogEntry;
  const official = {
    key: "official/openai/gpt-6.3-astra",
    routeId: "official",
    name: "GPT-6.3 Astra",
    harnesses: ["claude-code", "codex", "opencode"],
    unavailable: true,
    unavailableCode: "official_unavailable",
  } as unknown as ModelCatalogEntry;

  test("lists a found subscription with its reason but doesn't let it be picked", () => {
    expect(unpickableReason(found)).toBe("Found");
    expect(isModelCompatible(found, "codex")).toBe(true);
    expect(isModelSelectable(found, "codex")).toBe(false);
  });

  test("keeps run-time-checked routes selectable", () => {
    expect(unpickableReason(official)).toBeUndefined();
    expect(isModelSelectable(official, "claude-code")).toBe(true);
  });

  test("never auto-picks a found subscription as a default", () => {
    const pick = pickCompatibleModel([found, official], "codex", null);
    expect(pick?.routeId).toBe("official");
  });
});

describe("connection scope in the model picker", () => {
  test("only otherwise identical rows from different groups need a label", () => {
    const mine = entry({ key: "sonnet", routeKind: "byok", routeId: "mine", routeLabel: "Proxy", routeScope: "personal", harnesses: ["opencode"] });
    const team = { ...mine, id: "team", routeId: "team", routeScope: "workspace" as const };
    const other = { ...team, id: "other", routeId: "other", routeLabel: "Other proxy" };
    for (const query of ["", "sonnet"]) {
      for (const modelGrouping of ["route", "provider"] as const) {
        const { groups } = buildPickerGroups({ harnessModels: [mine, team, other], favorites: [], modelGrouping, query });
        const labels = Object.fromEntries(groups.flatMap((g) => g.rows.map((r) => [r.entry.routeId, r.scopeLabel])));
        expect(labels).toEqual({ mine: "Personal", team: "Workspace", other: undefined });
      }
    }
  });
});
