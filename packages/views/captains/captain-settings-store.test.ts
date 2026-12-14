import { describe, expect, test } from "bun:test";
import {
  CAPTAIN_SETTINGS_PANES,
  closeCaptainSettings,
  getCaptainSettingsState,
  normalizeCaptainSettingsPane,
  openCaptainSettings,
  setCaptainSettingsPane,
} from "./captain-settings-store";

describe("captain settings panes", () => {
  test("Lark is a section of Integrations now", () => {
    expect(CAPTAIN_SETTINGS_PANES).toContain("integrations");
    expect(CAPTAIN_SETTINGS_PANES as readonly string[]).not.toContain("lark");
  });

  test("the legacy lark pane id opens Integrations", () => {
    expect(normalizeCaptainSettingsPane("lark")).toBe("integrations");
    expect(normalizeCaptainSettingsPane("integrations")).toBe("integrations");
    expect(normalizeCaptainSettingsPane("nope")).toBe("general");
    expect(normalizeCaptainSettingsPane(undefined)).toBe("general");

    openCaptainSettings("bot-1", "lark");
    expect(getCaptainSettingsState()).toEqual({ open: true, captainId: "bot-1", pane: "integrations" });
    setCaptainSettingsPane("sharing");
    expect(getCaptainSettingsState()).toEqual({ open: true, captainId: "bot-1", pane: "sharing" });
    setCaptainSettingsPane("lark");
    expect(getCaptainSettingsState()).toEqual({ open: true, captainId: "bot-1", pane: "integrations" });
    closeCaptainSettings();
    expect(getCaptainSettingsState()).toEqual({ open: false });
  });
});
