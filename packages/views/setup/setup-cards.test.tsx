import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MagpieCard, MAGPIE_CARD_LINE, MAGPIE_CARD_TITLE } from "./magpie-guide";
import { SetupChecklist } from "./setup-checklist";
import { resolveSetupProgress } from "./setup-progress";
import { MagpieOnboardingRow } from "../onboarding/magpie-onboarding-row";

const LOADED = { github: true, devices: true, subscription: true, threads: true };

describe("Finish setting up card (TON-196, ref-2)", () => {
  test("title, ×, 'n of N' progress, dashed glyphs and one outline action for the next step", () => {
    const progress = resolveSetupProgress(
      {
        github: { appConfigured: true, installations: [{ id: 1 } as never] },
        devices: [],
        subscription: {},
        myThreads: [],
      },
      LOADED,
    );
    const html = renderToStaticMarkup(<SetupChecklist progress={progress} onAction={() => undefined} onClose={() => undefined} />);
    expect(html).toContain("Finish setting up");
    expect(html).toContain('aria-label="Close Finish setting up"');
    expect(html).toContain("1 of 4");
    expect(html).toContain('role="progressbar"');
    expect(html).toContain("Connect GitHub");
    expect(html).toContain("Set up a device");
    expect(html).toContain("Use your subscription");
    expect(html).toContain("Start your first thread");
    expect((html.match(/border-dashed/g) ?? []).length).toBe(3);
    expect(html).toContain('data-step="github" data-done="true"');
    // The one action is the next undone step, as an outline button (never the solid primary).
    expect(html).toContain(">Add a device</button>");
    expect(html).not.toContain('data-variant="primary"');
  });

  test("everything done: no action button", () => {
    const progress = resolveSetupProgress(
      {
        devices: [{ kind: "device", access: "shared" }],
        subscription: { gateway: { magpieReachable: true } },
        myThreads: [{ id: "t" }],
      },
      LOADED,
    );
    const html = renderToStaticMarkup(<SetupChecklist progress={progress} onAction={() => undefined} />);
    expect(html).toContain("3 of 3");
    expect(html).not.toContain("<button");
  });
});

describe("Magpie card (TON-196, ref-3) and onboarding row", () => {
  test("official icon on top, bold title, one muted line", () => {
    const html = renderToStaticMarkup(<MagpieCard onOpen={() => undefined} onClose={() => undefined} />);
    expect(html).toContain('data-slot="magpie-card"');
    expect(html).toContain('data-slot="magpie-app-icon"');
    expect(html).toContain("data:image/png;base64,");
    expect(html).toContain(MAGPIE_CARD_TITLE);
    expect(html).toContain(MAGPIE_CARD_LINE);
    expect(MAGPIE_CARD_TITLE).toBe("Use your subscription in Galaxia");
  });

  test("onboarding row: Set up Magpie until found, then connected with a muted check and no action", () => {
    const fresh = renderToStaticMarkup(<MagpieOnboardingRow found={false} onSetUp={() => undefined} />);
    expect(fresh).toContain("Recommended");
    expect(fresh).toContain("Set up Magpie");
    const found = renderToStaticMarkup(<MagpieOnboardingRow found onSetUp={() => undefined} />);
    expect(found).toContain("Connected");
    expect(found).not.toContain("Set up Magpie");
    expect(found).not.toContain("<button");
  });
});
