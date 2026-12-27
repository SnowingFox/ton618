import { describe, expect, test } from "bun:test";
import type { ProjectGitAddress } from "@ton618/core";
import { gitAddressView } from "./project-git-address-model";

const WEB = "https://git.example.org/acme/web.git";
const NEXT = "https://git.example.org/acme/next.git";
const ok = { ok: true, status: "ok", message: "The cloud can clone it with your account" } as const;
const refused = { ok: false, status: "no_access", message: "Connect GitHub to use acme/web: Settings → Account → Integrations → GitHub", fix: "connect_github" } as const;
const state = (s: Partial<ProjectGitAddress>): ProjectGitAddress => ({ address: "", check: ok, canEdit: true, ...s });

describe("Git address row (TON-368)", () => {
  test("nothing is said while it is checked, and nothing when it works", () => {
    expect(gitAddressView({ saved: WEB, draft: WEB }).line).toBeUndefined();
    const works = gitAddressView({ saved: WEB, draft: WEB, data: state({ address: WEB }) });
    expect([works.line, works.problem, works.canRecheck]).toEqual([undefined, false, false]);
    expect(gitAddressView({ saved: WEB, draft: WEB, loadError: new Error("x") })).toMatchObject({ problem: true, canRecheck: true });
    // Who may edit isn't known yet, so nobody can.
    expect(gitAddressView({ saved: WEB, draft: NEXT }).canSave).toBe(false);
  });

  test("a detected address is offered, never taken over", () => {
    const view = gitAddressView({ saved: "", draft: "", data: state({ detected: WEB }) });
    expect(view).toMatchObject({ offer: WEB, canSave: false, problem: false });
    expect(view.line).toContain(WEB);
    expect(gitAddressView({ saved: "", draft: "", data: state({ detected: WEB, canEdit: false }) }).offer).toBeUndefined();
    expect(gitAddressView({ saved: WEB, draft: WEB, data: state({ address: WEB, detected: NEXT }) })).toMatchObject({ offer: NEXT, problem: false });
  });

  test("a detected address the cloud can't clone says why instead", () => {
    expect(gitAddressView({ saved: "", draft: "", data: state({ detected: WEB, check: refused }) })).toMatchObject({
      offer: undefined, problem: true, line: "Connect GitHub to use acme/web", fix: "connect_github", canRecheck: true,
    });
  });

  test("a saved address that fails keeps its reason next to the folder's remote", () => {
    const check = { ok: false, status: "no_answer", message: "git.example.org didn't answer. Try again" } as const;
    expect(gitAddressView({ saved: WEB, draft: WEB, data: state({ address: WEB, detected: NEXT, check }) })).toMatchObject({
      offer: NEXT, problem: true, line: check.message, canRecheck: true,
    });
  });

  test("typing hides the old verdict; a refused save shows its reason", () => {
    const data = state({ address: WEB, check: refused });
    const typing = gitAddressView({ saved: WEB, draft: NEXT, data });
    expect(typing).toMatchObject({ canSave: true, problem: false });
    expect(typing.fix).toBeUndefined();
    const saveError = Object.assign(new Error("m"), { details: { gitCheck: { ...refused, message: "Not found.", fix: undefined } } });
    expect(gitAddressView({ saved: WEB, draft: NEXT, data, saveError })).toMatchObject({ canSave: true, problem: true, line: "Not found." });
    expect(gitAddressView({ saved: WEB, draft: NEXT, data, saveError: new Error("Only admins can change this") }).line).toBe("Only admins can change this");
    expect(gitAddressView({ saved: WEB, draft: " ", data })).toMatchObject({ canSave: true, clears: true });
  });
});
