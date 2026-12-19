import { describe, expect, test } from "bun:test";
import {
  MENTION_CATEGORIES,
  buildMentionRows,
  matchScore,
  mentionInsertText,
  nameToken,
  rankEntities,
  splitPath,
  type MentionEntity,
} from "./mention-model";

function ent(category: MentionEntity["category"], label: string, token: string, keywords?: string): MentionEntity {
  return {
    key: `${category}:${token}`,
    category,
    label,
    token,
    keywords,
    attachment: { id: `${category}:${token}`, kind: "mention", name: label },
  };
}

describe("matchScore", () => {
  test("prefers exact, then prefix, then word start, then substring", () => {
    expect(matchScore("captain", "captain")).toBe(0);
    expect(matchScore("captains", "cap")).toBe(1);
    expect(matchScore("hand work to a captain", "cap")).toBe(2);
    expect(matchScore("escapade", "cap")).toBe(3);
    expect(matchScore("thread", "cap")).toBe(Number.POSITIVE_INFINITY);
  });
});

describe("buildMentionRows", () => {
  const entities = {
    captains: [ent("captains", "Captain Ops", "Captain-Ops"), ent("captains", "galaxia", "galaxia")],
    threads: [ent("threads", "Docs site", "TH-12", "TH-12"), ent("threads", "Fix captain dialog", "TH-9", "TH-9")],
    files: [ent("files", "captain.go", "server/captain.go", "server")],
  };

  test("lists every category when nothing is typed", () => {
    const rows = buildMentionRows({ query: "", category: null, entities });
    expect(rows.map((r) => (r.kind === "category" ? r.category.id : "x"))).toEqual(
      MENTION_CATEGORIES.map((c) => c.id),
    );
  });

  test("a global search puts matching categories first, then entities by match quality", () => {
    const rows = buildMentionRows({ query: "cap", category: null, entities });
    expect(rows[0]).toEqual({ kind: "category", category: MENTION_CATEGORIES[1]! });
    const labels = rows.filter((r) => r.kind === "entity").map((r) => (r.kind === "entity" ? r.entity.label : ""));
    expect(labels).toEqual(["Captain Ops", "captain.go", "Fix captain dialog"]);
  });

  test("an open category filters only its own entities", () => {
    const rows = buildMentionRows({ query: "th-1", category: "threads", entities });
    expect(rows.map((r) => (r.kind === "entity" ? r.entity.token : ""))).toEqual(["TH-12"]);
  });
});

describe("helpers", () => {
  test("rankEntities keeps input order without a query", () => {
    const list = [ent("files", "b", "b"), ent("files", "a", "a")];
    expect(rankEntities(list, "").map((e) => e.token)).toEqual(["b", "a"]);
  });
  test("insert text and path/name helpers", () => {
    // A chip: `@`, the icon slot and the name with no-break spaces (TON-186); skills stay `@name`.
    expect(mentionInsertText(ent("people", "Ada Lovelace", "ada"))).toBe("@\u2007Ada\u00a0Lovelace ");
    expect(mentionInsertText(ent("skills", "review", "review"))).toBe("@review ");
    expect(splitPath("src/app/main.ts")).toEqual({ name: "main.ts", parent: "src/app" });
    expect(splitPath("README.md")).toEqual({ name: "README.md", parent: "" });
    expect(nameToken("  Captain  Ops ")).toBe("Captain-Ops");
  });
});
