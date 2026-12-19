import { describe, expect, test } from "bun:test";
import type { AuthProviders } from "@galaxia/core";
import { providerSignInError, signInLayout } from "./signin-model";

const p = (over: Partial<AuthProviders>): AuthProviders => ({ github: false, localMode: false, ...over });

describe("sign-in layout", () => {
  test("email off: GitHub and Google only, no form, divider or dev note", () => {
    expect(signInLayout(p({ github: true, google: true, email: false }))).toEqual({
      github: true,
      google: true,
      email: false,
      password: false,
      divider: false,
      devLogNote: false,
      empty: false,
    });
  });

  test("password sign-in shows only when the server says so", () => {
    expect(signInLayout(p({ github: true })).password).toBe(false);
    expect(signInLayout(p({ password: true }))).toMatchObject({ password: true, divider: false, empty: false });
    expect(signInLayout(p({ google: true, password: true }))).toMatchObject({ password: true, divider: true });
  });

  test("a missing email field (older server) means off", () => {
    const l = signInLayout(p({ github: true }));
    expect(l.email).toBe(false);
    expect(l.divider).toBe(false);
  });

  test("email on through dev_log (local dev) keeps the form, divider and note", () => {
    const l = signInLayout(p({ github: true, email: true, emailProvider: "dev_log" }));
    expect(l).toMatchObject({ email: true, divider: true, devLogNote: true });
  });

  test("email on through a real provider: no dev note", () => {
    expect(signInLayout(p({ google: true, email: true, emailProvider: "resend" })).devLogNote).toBe(false);
  });

  test("email only: no divider", () => {
    expect(signInLayout(p({ email: true, emailProvider: "smtp" }))).toMatchObject({ divider: false, empty: false });
  });

  test("nothing configured (or providers unknown) is the empty state", () => {
    expect(signInLayout(p({})).empty).toBe(true);
    expect(signInLayout(undefined).empty).toBe(true);
  });

  test("provider error codes", () => {
    expect(providerSignInError("email_in_use")).toContain("already belongs");
    expect(providerSignInError("google_access_denied")).toBe("Google sign-in was cancelled.");
    expect(providerSignInError("not_invited")).toBeUndefined();
  });
});
