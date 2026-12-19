import { describe, expect, test } from "bun:test";
import type { Connector } from "@galaxia/core";
import {
  connectorStatusView,
  connectorSummary,
  draftFromConnector,
  draftToCreateInput,
  draftToUpdateInput,
  emptyDraft,
  normalizeRepo,
  parseList,
  validateDraft,
} from "./connector-form";

const larkConnector: Connector = {
  id: "c1",
  kind: "lark",
  name: "Feishu",
  botId: "bot-1",
  enabled: true,
  status: "running",
  lark: { appId: "cli_x", appSecretSet: true, domain: "feishu", allowedUsers: ["ou_me", "me@x.com"] },
  createdAt: "",
  updatedAt: "",
};

describe("connector form", () => {
  test("parseList trims, splits on newlines/commas and dedupes", () => {
    expect(parseList(" ou_a\nou_b, ou_A ,\n\n")).toEqual(["ou_a", "ou_b"]);
  });

  test("normalizeRepo accepts URLs and rejects junk", () => {
    expect(normalizeRepo("https://github.com/acme/app.git")).toBe("acme/app");
    expect(normalizeRepo("github.com/acme/app/pull/3")).toBe("acme/app");
    expect(normalizeRepo("git@github.com:acme/app.git")).toBe("acme/app");
    expect(normalizeRepo("acme")).toBeUndefined();
  });

  test("validates required fields per kind", () => {
    expect(validateDraft(emptyDraft("lark"), false)).toContain("bot");
    const lark = { ...emptyDraft("lark", "bot-1"), larkAppId: "cli_x" };
    expect(validateDraft(lark, false)).toContain("Secret");
    expect(validateDraft(lark, true)).toBeUndefined();
    const gh = { ...emptyDraft("github", "bot-1"), githubRepos: "acme/app\nnope" };
    expect(validateDraft(gh, false)).toContain('"nope"');
  });

  test("github create input normalizes repos and logins, keeps the default trigger", () => {
    const draft = {
      ...emptyDraft("github", "bot-1", "octo"),
      githubRepos: "https://github.com/acme/app",
      githubAllowedLogins: "octo\n@hubot",
      githubTriggerWord: " ",
    };
    expect(draftToCreateInput(draft)).toEqual({
      kind: "github",
      name: undefined,
      botId: "bot-1",
      enabled: true,
      github: { repos: ["acme/app"], triggerWord: "@galaxia", allowedLogins: ["octo", "hubot"] },
    });
  });

  test("editing lark keeps the stored secret when the field is blank", () => {
    const draft = draftFromConnector(larkConnector);
    expect(draft.larkAppSecret).toBe("");
    const patch = draftToUpdateInput(draft);
    expect(patch.lark && "appSecret" in patch.lark).toBe(false);
    const withSecret = draftToUpdateInput({ ...draft, larkAppSecret: "new" });
    expect(withSecret.lark?.appSecret).toBe("new");
  });

  test("status view and summary", () => {
    expect(connectorStatusView(larkConnector)).toEqual({ tone: "ok", label: "Connected" });
    expect(connectorStatusView({ ...larkConnector, enabled: false }).label).toBe("Disabled");
    expect(connectorStatusView({ ...larkConnector, status: "error" }).tone).toBe("error");
    expect(connectorSummary(larkConnector)).toBe("Feishu app cli_x · Linked workspace members");
    expect(
      connectorSummary({ ...larkConnector, lark: { ...larkConnector.lark!, access: { mode: "allowlist", people: ["u1"], groups: [], groupChats: false } } }),
    ).toBe("Feishu app cli_x · 1 person · direct messages only");
  });
});
