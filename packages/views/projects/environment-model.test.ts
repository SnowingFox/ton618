import { describe, expect, test } from "bun:test";
import type { EnvironmentSpec, Prebuild } from "@ton618/core";
import {
  draftToSpec,
  draftsEqual,
  emptyRepoDraft,
  emptyTaskDraft,
  parseEnvVars,
  prebuildElapsedMs,
  prebuildStatusMeta,
  specToDraft,
  validateDraft,
} from "./environment-model";

const SPEC: EnvironmentSpec = {
  format_version: 1,
  size: "large",
  repositories: [
    {
      url: "https://github.com/acme/app.git",
      branch: "main",
      scripts: { initialize: "pnpm install --frozen-lockfile", refresh: "pnpm install" },
      timeouts: { initialize: 900 },
      prebuild: true,
    },
    { url: "https://github.com/acme/docs.git", lazy: true, prebuild: false },
  ],
  startup: [
    { name: "db", command: "docker compose up -d --wait postgres" },
    { name: "web", command: "pnpm dev", port: 3000, timeout: 120 },
  ],
  commands: [{ name: "test", command: "pnpm test" }],
  env: { NODE_ENV: "development" },
  prebuild: { enabled: true, smallerSizes: true },
};

describe("environment draft", () => {
  test("spec → draft → spec round-trips", () => {
    expect(draftToSpec(specToDraft(SPEC), SPEC)).toEqual(SPEC);
  });

  test("what a setup file owns goes back as it came, and the rest can change", () => {
    const task = { name: "api", command: "make run ", cwd: "/workspace/app", port: 8080, repo: "https://github.com/acme/app.git" };
    const command = { name: "check", command: "make check", repo: "https://github.com/acme/app.git" };
    const scripts = { initialize: "make all\n" };
    const spec: EnvironmentSpec = {
      ...SPEC,
      repositories: [{ url: "https://github.com/acme/app.git", scripts, timeouts: { initialize: 900 }, prebuild: true, source: "repo", sourceRef: "a1" }],
      startup: [task, ...SPEC.startup!],
      commands: [command],
    };
    const draft = specToDraft(spec);
    draft.size = "small";
    draft.image = "team/base:2";
    const out = draftToSpec(draft, spec);
    expect(out.repositories[0]).toEqual({ url: "https://github.com/acme/app.git", scripts, timeouts: { initialize: 900 }, prebuild: true });
    expect(out.startup).toEqual([task, ...SPEC.startup!]);
    expect(out.commands).toEqual([command]);
    expect([out.size, out.image]).toEqual(["small", "team/base:2"]);
    expect(draftsEqual(draft, specToDraft(spec))).toBe(false);
  });

  test("blank optional fields are left out of the spec", () => {
    const draft = specToDraft({ format_version: 1, repositories: [], prebuild: { enabled: false } });
    draft.repositories.push({ ...emptyRepoDraft(), url: " https://github.com/acme/x.git " });
    expect(draftToSpec(draft)).toEqual({
      format_version: 1,
      repositories: [{ url: "https://github.com/acme/x.git", prebuild: true }],
      prebuild: { enabled: false },
    });
  });

  test("lazy repositories are never part of a snapshot; smaller sizes need snapshots on", () => {
    const draft = specToDraft(SPEC);
    draft.repositories[1] = { ...draft.repositories[1]!, prebuild: true };
    draft.prebuildEnabled = false;
    const spec = draftToSpec(draft);
    expect(spec.repositories[1]?.prebuild).toBe(false);
    expect(spec.prebuild).toEqual({ enabled: false });
  });

  test("validation enforces required fields and timeout ranges", () => {
    const draft = specToDraft(SPEC);
    draft.repositories[0] = { ...draft.repositories[0]!, url: "", initializeTimeout: "30" };
    draft.startup.push({ ...emptyTaskDraft(), name: "web", command: "", port: "70000", timeout: "0" });
    const { valid, errors } = validateDraft(draft);
    expect(valid).toBe(false);
    expect(errors["repositories.0.url"]).toBe("Repository URL is required");
    expect(errors["repositories.0.initializeTimeout"]).toBe("Timeout must be a whole number from 60 to 3600");
    expect(errors["startup.2.name"]).toBe("Names must be unique");
    expect(errors["startup.2.command"]).toBe("Command is required");
    expect(errors["startup.2.port"]).toBe("Port must be a whole number from 1 to 65535");
    expect(errors["startup.2.timeout"]).toBe("Timeout must be a whole number from 1 to 3600");
    expect(validateDraft(specToDraft(SPEC)).valid).toBe(true);
  });

  test("dirty check", () => {
    const a = specToDraft(SPEC);
    const b = specToDraft(SPEC);
    expect(draftsEqual(a, b)).toBe(true);
    b.env = "NODE_ENV=production";
    expect(draftsEqual(a, b)).toBe(false);
  });
});

describe("parseEnvVars", () => {
  test("parses KEY=value lines, quotes, comments and export", () => {
    expect(
      parseEnvVars('# comment\nA=1\n\nexport B="two words"\nC=\'x=y\'\nD='),
    ).toEqual({ env: { A: "1", B: "two words", C: "x=y", D: "" }, errors: [] });
  });

  test("reports bad lines with their number", () => {
    const parsed = parseEnvVars("GOOD=1\nnot a var\n1BAD=2");
    expect(parsed.env).toEqual({ GOOD: "1" });
    expect(parsed.errors).toEqual([
      "Line 2: expected KEY=value",
      'Line 3: "1BAD" isn\'t a valid variable name',
    ]);
  });
});

describe("prebuilds", () => {
  const base: Prebuild = {
    id: "pb",
    environmentId: "env",
    envVersion: 1,
    buildKey: "k",
    provider: "docker",
    sizeTier: "64",
    status: "building",
    isCurrent: false,
    trigger: "manual",
    durationMs: 0,
    createdAt: "2026-12-11T12:00:00Z",
  };

  test("elapsed time is the recorded duration or live time since start", () => {
    const now = Date.parse("2026-12-11T12:01:30Z");
    expect(prebuildElapsedMs({ ...base, durationMs: 42_000 }, now)).toBe(42_000);
    expect(prebuildElapsedMs({ ...base, startedAt: "2026-12-11T12:00:00Z" }, now)).toBe(90_000);
    expect(
      prebuildElapsedMs(
        { ...base, startedAt: "2026-12-11T12:00:00Z", completedAt: "2026-12-11T12:00:10Z" },
        now,
      ),
    ).toBe(10_000);
    expect(prebuildElapsedMs(base, now)).toBeUndefined();
  });

  test("status meta marks queued/building as live", () => {
    expect(prebuildStatusMeta("building").live).toBe(true);
    expect(prebuildStatusMeta("queued").live).toBe(true);
    expect(prebuildStatusMeta("ready").live).toBe(false);
    expect(prebuildStatusMeta("test").label).toBe("Test build");
    expect(prebuildStatusMeta("weird").label).toBe("weird");
  });
});
