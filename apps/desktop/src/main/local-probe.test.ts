import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  parseClaudeAuthStatus,
  parseCodexLoginStatus,
  parseSkillFrontmatter,
  probeLocalAuth,
  scanLocalSkillsAndMCP,
} from "./local-probe";

describe("local-probe", () => {
  const dirs: string[] = [];

  function makeTempHome(): string {
    const dir = mkdtempSync(join(tmpdir(), "galaxia-local-probe-"));
    dirs.push(dir);
    return dir;
  }

  afterEach(() => {
    for (const dir of dirs.splice(0)) {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("parses claude auth status and codex login status outputs", () => {
    assert.deepEqual(
      parseClaudeAuthStatus(
        JSON.stringify({
          loggedIn: true,
          authMethod: "oauth",
          subscriptionType: "max",
        }),
      ),
      { login: "subscription", plan: "max" },
    );
    assert.deepEqual(
      parseClaudeAuthStatus(
        JSON.stringify({ loggedIn: true, authMethod: "api_key" }),
      ),
      { login: "api-key", plan: "API Key" },
    );
    assert.deepEqual(
      parseClaudeAuthStatus(JSON.stringify({ loggedIn: false })),
      { login: "signed-out", plan: null },
    );
    assert.deepEqual(parseCodexLoginStatus("Logged in using ChatGPT"), {
      login: "subscription",
      plan: "ChatGPT",
    });
    assert.deepEqual(parseCodexLoginStatus("Logged in using API key"), {
      login: "api-key",
      plan: "API Key",
    });
    assert.deepEqual(parseCodexLoginStatus("Not logged in"), {
      login: "signed-out",
      plan: null,
    });
  });

  it("scans skills across claude/codex/agents with deduplication and parses Claude MCP configs", () => {
    const home = makeTempHome();

    const claudeSkillDir = join(home, ".claude", "skills", "deploy");
    const codexDupDir = join(home, ".codex", "skills", "deploy-dup");
    const agentsSkillDir = join(home, ".agents", "skills", "lint-fix");
    const oversizedDir = join(home, ".agents", "skills", "huge");
    mkdirSync(claudeSkillDir, { recursive: true });
    mkdirSync(codexDupDir, { recursive: true });
    mkdirSync(agentsSkillDir, { recursive: true });
    mkdirSync(oversizedDir, { recursive: true });

    writeFileSync(
      join(claudeSkillDir, "SKILL.md"),
      "---\nname: Deploy\ndescription: \"Ship releases safely\"\n---\n# Deploy\n",
      "utf8",
    );
    writeFileSync(
      join(codexDupDir, "SKILL.md"),
      "---\nname: deploy\ndescription: Duplicate should be ignored\n---\n# Dup\n",
      "utf8",
    );
    writeFileSync(
      join(agentsSkillDir, "SKILL.md"),
      "# Lint Fix\nNo frontmatter\n",
      "utf8",
    );
    writeFileSync(
      join(oversizedDir, "SKILL.md"),
      "x".repeat(256 * 1024 + 10),
      "utf8",
    );

    writeFileSync(
      join(home, ".claude.json"),
      JSON.stringify({
        mcpServers: {
          github: {
            command: "npx",
            args: ["-y", "@modelcontextprotocol/server-github"],
            env: { GITHUB_TOKEN: "tok" },
          },
          remoteApi: {
            url: "https://mcp.example.com/sse",
            headers: { Authorization: "Bearer x" },
          },
        },
      }),
      "utf8",
    );
    mkdirSync(join(home, ".claude"), { recursive: true });
    writeFileSync(
      join(home, ".claude", "settings.json"),
      JSON.stringify({
        mcpServers: {
          github: { command: "ignored-duplicate" },
          sqlite: { command: "uvx", args: ["mcp-server-sqlite"] },
        },
      }),
      "utf8",
    );

    const res = scanLocalSkillsAndMCP(home);
    assert.equal(res.desktopRequired, false);
    assert.equal(res.skills.length, 2);
    assert.equal(res.skills[0]?.name, "Deploy");
    assert.equal(res.skills[0]?.description, "Ship releases safely");
    assert.equal(res.skills[0]?.source, "claude-code");
    assert.equal(res.skills[1]?.name, "lint-fix");
    assert.equal(res.skills[1]?.source, "agents");

    assert.equal(res.mcpServers.length, 3);
    assert.deepEqual(
      res.mcpServers.map((m) => [m.name, m.transport]),
      [
        ["github", "stdio"],
        ["remoteApi", "http"],
        ["sqlite", "stdio"],
      ],
    );
    assert.equal(parseSkillFrontmatter("fallback", "no frontmatter").name, "fallback");
  });

  it("probes magpie from ~/.config/magpie/gateway.json", async () => {
    const home = makeTempHome();
    mkdirSync(join(home, ".config", "magpie"), { recursive: true });
    writeFileSync(
      join(home, ".config", "magpie", "gateway.json"),
      JSON.stringify({ addr: "127.0.0.1:4444" }),
      "utf8",
    );

    const probedUrls: string[] = [];
    const fakeFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      probedUrls.push(url);
      if (url === "http://127.0.0.1:4444/v1/models") {
        return new Response(
          JSON.stringify({ data: [{ id: "m1" }, { id: "m2" }] }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response("nope", { status: 404 });
    }) as typeof globalThis.fetch;

    const result = await probeLocalAuth({ home, fetchImpl: fakeFetch });
    assert.deepEqual(result.magpie, {
      reachable: true,
      url: "http://127.0.0.1:4444",
      modelCount: 2,
    });
    assert.equal(probedUrls[0], "http://127.0.0.1:4444/v1/models");
  });
});
