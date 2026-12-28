import { describe, expect, test } from "bun:test";
import { ADMIN_PAGES } from "../admin/admin-registry";
import { adminPaletteEntries } from "./command-palette-admin";

const slugs = (q: string, machines = true, operator = true) =>
  adminPaletteEntries(ADMIN_PAGES, q, { machines, operator }).map((p) => p.slug);

describe("adminPaletteEntries (TON-130 F12)", () => {
  test("an unrelated query shows no admin page", () => {
    expect(slugs("Smoke")).toEqual([]);
    expect(slugs("smoke test thread")).toEqual([]);
  });

  test("word-prefix matches on title, keywords and 'admin'", () => {
    expect(slugs("mach")).toContain("machines");
    expect(slugs("admin")).toEqual(ADMIN_PAGES.map((p) => p.slug));
    expect(slugs("admin gate")).toEqual(["gateway"]);
  });

  test("machines is hidden when cloud machines are off", () => {
    expect(slugs("", false)).not.toContain("machines");
    expect(slugs("machines", false)).toEqual([]);
    expect(slugs("")).toContain("machines");
  });

  test("operator-only pages are hidden from workspace admins", () => {
    const wsAdmin = slugs("", false, false);
    expect(wsAdmin).not.toContain("cloud");
    expect(wsAdmin).not.toContain("updates");
    expect(wsAdmin).not.toContain("machines");
    expect(wsAdmin).toEqual(["overview", "runs", "stability", "gateway", "billing", "permissions"]);
  });
});
