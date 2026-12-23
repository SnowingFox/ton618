import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type PlatformAdapter, type UserPreferences } from "@ton618/core";
import { settingsNavigation } from "../settings/settings-registry";
import { AnswerAdsSetting } from "./answer-ads-setting";

function row(answerAds: PlatformAdapter["answerAds"], saved?: boolean): string {
  const client = createDefaultQueryClient();
  if (saved !== undefined) client.setQueryData(queryKeys.preferences.all, { answerAds: saved } as UserPreferences);
  const platform = { isDesktop: false, os: "web", apiBaseUrl: "https://example.test", wsBaseUrl: "wss://example.test", openExternal: () => undefined, answerAds } as PlatformAdapter;
  return renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={client} autoConnectWorkspaceEvents={false}>
      <AnswerAdsSetting />
    </CoreProvider>,
  );
}

describe("the ads switch in Settings", () => {
  test("stands only where the site has ads, real ones or the sample", () => {
    expect(row(undefined, true)).toBe("");
    expect(row({ live: false, sample: false }, true)).toBe("");
    for (const ads of [{ live: true, sample: false }, { live: false, sample: true }]) expect(row(ads, true)).toContain("Ads above the message box");
  });

  test("shows what is saved, and a placeholder of its size until that is known", () => {
    const site = { live: true, sample: true };
    expect(row(site, true)).toContain('aria-checked="true"');
    expect(row(site, false)).toContain('aria-checked="false"');
    expect(row(site)).not.toContain('role="switch"');
    expect(row(site)).toContain('data-slot="skeleton"');
  });

  test("the settings search finds it only there", () => {
    expect(settingsNavigation("account", "sponsored", true).rows.map((r) => r.title)).toEqual(["Ads above the message box"]);
    expect(settingsNavigation("account", "sponsored").rows).toEqual([]);
  });
});
