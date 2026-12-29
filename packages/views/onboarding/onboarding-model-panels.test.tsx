import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient } from "@ton618/core";
import { ONBOARDING_STEPS, STEP_NAMES, TOTAL_STEPS } from "./onboarding-model";
import { onboardingModelPanels, type OnboardingModelPanel } from "./onboarding-model-panels";
import { OnboardingModelsStep, type OnboardingModelsStepProps } from "./onboarding-models-step";
import { OnboardingStepProgress } from "./onboarding-wizard-nav";

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).reverse().forEach((back) => back()));
const add = (panel: OnboardingModelPanel) => undo.push(onboardingModelPanels.add(panel));

const baseProps: OnboardingModelsStepProps = {
  isDesktop: false,
  os: "web",
  hasLocalProbe: false,
  hasDesktopAuth: false,
  desktopDownloadUrl: "https://example.com/desktop",
  magpieFound: false,
  probeState: { loading: false, result: null, relayOnline: false, enrollingRelay: false },
  desktopSources: [],
  onRescan: () => undefined,
  onConnectSource: () => undefined,
  onEnrollRelay: () => undefined,
  byokOpen: false,
  onToggleByok: () => undefined,
  byokPresetId: "anthropic",
  onByokPresetChange: () => undefined,
  byokScope: "personal",
  onByokScopeChange: () => undefined,
  byokApiKey: "",
  onByokApiKeyChange: () => undefined,
  savedByokLabels: [],
  savingByok: false,
  onSaveByok: () => undefined,
};

function renderModels(overrides: Partial<OnboardingModelsStepProps> = {}): string {
  const queryClient = createDefaultQueryClient();
  return renderToStaticMarkup(
    <CoreProvider
      platform={{
        isDesktop: false,
        os: "web",
        apiBaseUrl: "https://example.com",
        wsBaseUrl: "wss://example.com",
        openExternal: () => undefined,
      }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <OnboardingModelsStep {...baseProps} {...overrides} />
    </CoreProvider>,
  );
}

describe("onboarding step list (without local skills import)", () => {
  test("has 6 consecutive steps and omits Skills & MCP", () => {
    expect(TOTAL_STEPS).toBe(6);
    expect(STEP_NAMES).toEqual(["Workspace", "Profile", "Device", "Models", "Essentials", "Plan"]);
    expect(ONBOARDING_STEPS).toEqual({
      workspace: 1,
      profile: 2,
      device: 3,
      models: 4,
      github: 5,
      plan: 6,
    });
    expect("skills" in ONBOARDING_STEPS).toBe(false);
  });

  test("stepper renders 6 segments", () => {
    const html = renderToStaticMarkup(
      <OnboardingStepProgress step={4} total={TOTAL_STEPS} stepName="Models" canAdvance onSelectStep={() => undefined} />,
    );
    expect(html).toContain("Step 4 of 6");
    expect(html).toContain("Models");
    expect(html).toContain('aria-label="Go to step 6"');
    expect(html).not.toContain('aria-label="Go to step 7"');
    expect(html).not.toContain("Skills");
  });
});

describe("onboardingModelPanels extension point", () => {
  test("default build renders subscriptions and BYOK in order", () => {
    expect(onboardingModelPanels.all().map((p) => p.id)).toEqual(["subscriptions", "byok"]);
    const html = renderModels();
    expect(html).toContain("Bring a model subscription");
    expect(html).toContain("Claude Code");
    expect(html).toContain("Add an API key (BYOK)");
    expect(html.indexOf("Bring a model subscription")).toBeLessThan(
      html.indexOf("Add an API key (BYOK)"),
    );
  });

  test("an added panel slots into its order between subscriptions and BYOK", () => {
    add({
      id: "acme-relay",
      order: 15,
      Panel: () => <section data-slot="acme-relay">Acme Relay</section>,
    });
    const html = renderModels();
    expect(html).toContain("Acme Relay");
    expect(html.indexOf("Bring a model subscription")).toBeLessThan(html.indexOf("Acme Relay"));
    expect(html.indexOf("Acme Relay")).toBeLessThan(html.indexOf("Add an API key (BYOK)"));
  });

  test("a panel can replace subscriptions while keeping BYOK", () => {
    add({
      id: "acme-models",
      replaces: "subscriptions",
      Panel: () => <section data-slot="acme-models">Connect Acme Models</section>,
    });
    const html = renderModels();
    expect(html).toContain("Connect Acme Models");
    expect(html).not.toContain("Bring a model subscription");
    expect(html).not.toContain("Claude Code");
    expect(html).toContain("Add an API key (BYOK)");
  });

  test("a downstream build can replace subscriptions and suppress BYOK", () => {
    add({
      id: "acme-models",
      replaces: "subscriptions",
      Panel: () => <section data-slot="acme-models">Only Acme Models</section>,
    });
    add({
      id: "hide-byok",
      replaces: "byok",
      Panel: () => null,
    });
    const html = renderModels();
    expect(html).toContain("Only Acme Models");
    expect(html).not.toContain("Bring a model subscription");
    expect(html).not.toContain("Add an API key (BYOK)");
  });

  test("useShown false restores the replaced default panel; undefined renders a skeleton", () => {
    let state: boolean | undefined = false;
    add({
      id: "acme-models",
      replaces: "subscriptions",
      useShown: () => state,
      Panel: () => <section>Custom Provider Flow</section>,
    });

    const fallbackHtml = renderModels();
    expect(fallbackHtml).toContain("Bring a model subscription");
    expect(fallbackHtml).not.toContain("Custom Provider Flow");

    state = undefined;
    const loadingHtml = renderModels();
    expect(loadingHtml).toContain('data-slot="onboarding-model-panel-skeleton"');
    expect(loadingHtml).not.toContain("Bring a model subscription");
    expect(loadingHtml).not.toContain("Custom Provider Flow");

    state = true;
    const activeHtml = renderModels();
    expect(activeHtml).toContain("Custom Provider Flow");
    expect(activeHtml).not.toContain("Bring a model subscription");
  });
});
