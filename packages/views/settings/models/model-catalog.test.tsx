import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type ModelCatalogEntry,
  type PlatformAdapter,
} from "@ton618/core";
import {
  CustomProviderLogo,
  DeepSeekLogo,
  GeminiLogo,
  KimiLogo,
  TooltipProvider,
  ZaiLogo,
} from "@ton618/ui";
import { countProviders, modelProviderKey } from "./model-catalog";
import { ModelCatalogSection } from "./model-catalog-section";

const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

function gatewayEntry(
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

describe("modelProviderKey and countProviders", () => {
  test("infers makers for prefixed gateway models and falls back for unknown ones", () => {
    const models: ModelCatalogEntry[] = [
      gatewayEntry("gemini-4-neon"),
      gatewayEntry("deepseek-v4.1-flash"),
      gatewayEntry("glm-5.3"),
      gatewayEntry("kimi-k3"),
      gatewayEntry("kimi-k2.5"),
      gatewayEntry("gemini-4-hydrogen", { maker: "gateway" }), // non-maker value falls through to inference
      gatewayEntry("house-model", { provider: "custom" }),
    ];

    expect(models.map(modelProviderKey)).toEqual([
      "google",
      "deepseek",
      "zai",
      "kimi",
      "kimi",
      "google",
      "custom",
    ]);

    expect(countProviders(models)).toEqual([
      { key: "google", label: "Google", count: 2 },
      { key: "kimi", label: "Moonshot AI", count: 2 },
      { key: "custom", label: "Custom", count: 1 },
      { key: "deepseek", label: "DeepSeek", count: 1 },
      { key: "zai", label: "Z.ai", count: 1 },
    ]);
  });

  test("honors explicit known maker and falls back to provider when model name is generic", () => {
    expect(
      modelProviderKey(
        gatewayEntry("custom-alias", {
          maker: "moonshotai",
          providerModelId: "proxy/custom-alias",
        }),
      ),
    ).toBe("kimi");

    expect(
      modelProviderKey(
        gatewayEntry("ft:org-1", {
          provider: "openai",
          providerModelId: "ft:org-1",
        }),
      ),
    ).toBe("openai");
  });

  test("handles unknown namespaces matching Object.prototype keys without throwing", () => {
    const protoModels: ModelCatalogEntry[] = [
      gatewayEntry("blue", {
        id: "byok:1:constructor/blue",
        key: "constructor/blue",
        providerModelId: "constructor/blue",
        provider: "constructor",
        maker: "constructor",
      }),
      gatewayEntry("green", {
        id: "byok:1:toString/green",
        key: "toString/green",
        providerModelId: "toString/green",
        provider: "toString",
      }),
    ];
    expect(protoModels.map(modelProviderKey)).toEqual(["constructor", "tostring"]);
    expect(countProviders(protoModels)).toEqual([
      { key: "constructor", label: "Constructor", count: 1 },
      { key: "tostring", label: "Tostring", count: 1 },
    ]);

    const queryClient = createDefaultQueryClient();
    queryClient.setQueryData(queryKeys.models.all, protoModels);
    queryClient.setQueryData(queryKeys.gateway.status(), { officialOff: true });
    const html = renderToStaticMarkup(
      <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
        <TooltipProvider>
          <ModelCatalogSection />
        </TooltipProvider>
      </CoreProvider>,
    );
    expect(html).toContain("Constructor");
    expect(html).toContain(">blue<");
  });
});

describe("ModelCatalogSection", () => {
  test("renders maker logos on gateway rows, real maker filter chips, and keeps route header", () => {
    const models: ModelCatalogEntry[] = [
      gatewayEntry("gemini-4-neon"),
      gatewayEntry("deepseek-v4.1-flash"),
      gatewayEntry("glm-5.3"),
      gatewayEntry("kimi-k3"),
      gatewayEntry("kimi-k2.5"),
    ];
    const queryClient = createDefaultQueryClient();
    queryClient.setQueryData(queryKeys.models.all, models);
    queryClient.setQueryData(queryKeys.gateway.status(), { officialOff: true });

    const html = renderToStaticMarkup(
      <CoreProvider
        platform={platform}
        queryClient={queryClient}
        autoConnectWorkspaceEvents={false}
      >
        <TooltipProvider>
          <ModelCatalogSection />
        </TooltipProvider>
      </CoreProvider>,
    );

    // Top provider filter rail shows real makers, not "Gateway".
    const railMatch = html.match(/data-slot="provider-rail"[^>]*>([\s\S]*?)<\/div>/);
    expect(railMatch).not.toBeNull();
    const railHtml = railMatch![1]!;
    expect(railHtml).toContain("Google");
    expect(railHtml).toContain("DeepSeek");
    expect(railHtml).toContain("Z.ai");
    expect(railHtml).toContain("Moonshot AI");
    expect(railHtml).not.toContain("Gateway");

    // Route group header still shows the route label and route icon.
    expect(html).toContain(">Gateway<");
    expect(html).toContain(
      renderToStaticMarkup(<CustomProviderLogo size={11} mono />),
    );

    // Model rows render their real maker logos (14px mono), never the 14px custom fallback.
    expect(html).toContain(
      renderToStaticMarkup(<GeminiLogo size={14} mono className="shrink-0" />),
    );
    expect(html).toContain(
      renderToStaticMarkup(<DeepSeekLogo size={14} mono className="shrink-0" />),
    );
    expect(html).toContain(
      renderToStaticMarkup(<ZaiLogo size={14} mono className="shrink-0" />),
    );
    expect(html).toContain(
      renderToStaticMarkup(<KimiLogo size={14} mono className="shrink-0" />),
    );
    expect(html).not.toContain(
      renderToStaticMarkup(<CustomProviderLogo size={14} mono className="shrink-0" />),
    );
  });
});
