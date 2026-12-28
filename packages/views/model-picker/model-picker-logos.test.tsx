import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ModelCatalogEntry } from "@ton618/core";
import {
  CustomProviderLogo,
  DeepSeekLogo,
  GeminiLogo,
  KimiLogo,
  ZaiLogo,
} from "@ton618/ui";
import { resolveModelBrandLogo, resolveModelProviderLogo } from "../common/format";
import { buildPickerGroups } from "./model-picker-groups";
import { ModelPickerListBody } from "./model-picker-list";

function gatewayModel(
  name: string,
  overrides: Partial<ModelCatalogEntry> = {},
): ModelCatalogEntry {
  const prefixed = `proxy/${name}`;
  return {
    id: `gateway:${prefixed}`,
    key: prefixed,
    name,
    provider: "gateway",
    routeId: "gateway",
    routeKind: "byok",
    routeLabel: "Gateway",
    harnesses: ["claude-code", "opencode"],
    contextWindow: 200_000,
    efforts: ["low", "medium", "high"],
    providerModelId: prefixed,
    ...overrides,
  };
}

describe("composer model picker maker logos", () => {
  test("resolveModelProviderLogo and resolveModelBrandLogo infer makers for prefixed gateway models", () => {
    const cases: Array<[ModelCatalogEntry, string, string]> = [
      [gatewayModel("gemini-4-neon"), "google", "google"],
      [gatewayModel("deepseek-v4.1-flash"), "deepseek", "deepseek"],
      [gatewayModel("glm-5.3"), "zai", "zai"],
      [gatewayModel("kimi-k3"), "kimi", "kimi"],
      [gatewayModel("kimi-k2.5"), "kimi", "kimi"],
      [gatewayModel("grok-4.7", { maker: "gateway" }), "xai", "grok"],
      [gatewayModel("house-model", { provider: "custom" }), "custom", "custom"],
    ];

    for (const [entry, wantProvider, wantBrand] of cases) {
      expect(resolveModelProviderLogo(entry)).toBe(wantProvider);
      expect(resolveModelBrandLogo(entry)).toBe(wantBrand);
    }
  });

  test("groups prefixed gateway models under their makers and renders maker logos in ModelPickerListBody", () => {
    const harnessModels: ModelCatalogEntry[] = [
      gatewayModel("gemini-4-neon"),
      gatewayModel("deepseek-v4.1-flash"),
      gatewayModel("glm-5.3"),
      gatewayModel("kimi-k3"),
      gatewayModel("kimi-k2.5"),
      gatewayModel("house-model", { provider: "custom" }),
    ];

    const { groups } = buildPickerGroups({
      harnessModels,
      favorites: [],
      modelGrouping: "provider",
      query: "",
    });
    expect(groups.map((g) => g.label)).toEqual([
      "Google",
      "DeepSeek",
      "Moonshot AI",
      "Z.ai",
      "Custom",
    ]);

    const html = renderToStaticMarkup(
      <ModelPickerListBody
        mobileMode={false}
        loading={false}
        harness="claude-code"
        harnessModelCount={harnessModels.length}
        officialOff={false}
        query=""
        groups={groups}
        olderRows={[]}
        showOlder={false}
        onToggleShowOlder={() => undefined}
        activeKey={null}
        highlightedRowId={null}
        onOpenSettings={() => undefined}
        onSelectRow={() => undefined}
        rowPointerProps={() => ({
          onPointerMove: () => undefined,
          onPointerLeave: () => undefined,
          onMouseDown: () => undefined,
        })}
      />,
    );

    const normalizeGradientIds = (s: string) =>
      s.replace(/lobe-gemini-[a-zA-Z0-9_-]+/g, "lobe-gemini-ID");
    expect(normalizeGradientIds(html)).toContain(
      normalizeGradientIds(
        renderToStaticMarkup(<GeminiLogo size={14} className="shrink-0" />),
      ),
    );
    expect(html).toContain(
      renderToStaticMarkup(<DeepSeekLogo size={14} className="shrink-0" />),
    );
    expect(html).toContain(
      renderToStaticMarkup(<ZaiLogo size={14} className="shrink-0" />),
    );
    expect(html).toContain(
      renderToStaticMarkup(<KimiLogo size={14} className="shrink-0" />),
    );
    // Unknown model still renders the fallback icon.
    expect(html).toContain(
      renderToStaticMarkup(<CustomProviderLogo size={14} className="shrink-0" />),
    );
  });

  test("handles Object.prototype namespace prefixes and partial catalogs with opaque providerModelId", () => {
    const protoModel = gatewayModel("blue", {
      id: "byok:1:constructor/blue",
      key: "constructor/blue",
      providerModelId: "constructor/blue",
      provider: "constructor",
    });
    const opaqueGemini = gatewayModel("Gemini 4 Neon", {
      id: "gateway:opaque-1",
      key: "relay/blue",
      providerModelId: "relay/blue",
    });
    const opaqueDeepSeek = gatewayModel("DeepSeek V4.1 Flash", {
      id: "gateway:opaque-2",
      key: "relay/opaque",
      providerModelId: "relay/opaque",
    });
    const knownKeyOnly = gatewayModel("Fast Model", {
      id: "gateway:opaque-3",
      key: "proxy/kimi-k3",
      providerModelId: "relay/opaque",
    });
    const knownProviderOnly = gatewayModel("Internal Alias", {
      id: "gateway:opaque-4",
      key: "relay/alias",
      providerModelId: "relay/alias",
      provider: "google",
    });

    expect(resolveModelProviderLogo(protoModel)).toBe("constructor");
    expect(resolveModelBrandLogo(protoModel)).toBe("constructor");
    expect(resolveModelProviderLogo(opaqueGemini)).toBe("google");
    expect(resolveModelProviderLogo(opaqueDeepSeek)).toBe("deepseek");
    expect(resolveModelProviderLogo(knownKeyOnly)).toBe("kimi");
    expect(resolveModelProviderLogo(knownProviderOnly)).toBe("google");

    const { groups } = buildPickerGroups({
      harnessModels: [protoModel, opaqueGemini],
      favorites: [],
      modelGrouping: "provider",
      query: "",
    });
    expect(groups.map((g) => g.label)).toEqual(["Google", "Constructor"]);
  });
});
