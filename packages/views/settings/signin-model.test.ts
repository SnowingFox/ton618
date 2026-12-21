import { describe, expect, test } from "bun:test";
import type { AuthProviders } from "@ton618/core";
import { providerSignInError, signInLayout } from "./signin-model";

const p = (over: Partial<AuthProviders>): AuthProviders => ({ github: false, localMode: false, ...over });

describe("sign-in layout", () => {
  test("email off: GitHub and Google only, no form, divider or dev note", () => {
    expect(signInLayout(p({ github: true, google: true, email: false }))).toEqual({
      github: true,
      google: true,
      sso: false,
      ssoName: "SSO",
      email: false,
      password: false,
      divider: false,
      devLogNote: false,
      empty: false,
    });
  });

  test("SSO only and multi-provider SSO layouts", () => {
    expect(signInLayout(p({ sso: true, ssoName: "  Company SSO  " }))).toEqual({
      github: false,
      google: false,
      sso: true,
      ssoName: "Company SSO",
      email: false,
      password: false,
      divider: false,
      devLogNote: false,
      empty: false,
    });
    expect(signInLayout(p({ sso: true, ssoName: "   " }))).toMatchObject({
      sso: true,
      ssoName: "SSO",
      empty: false,
    });
    expect(signInLayout(p({ github: true, google: true, sso: true, ssoName: "Corp ID", email: true }))).toMatchObject({
      github: true,
      google: true,
      sso: true,
      ssoName: "Corp ID",
      divider: true,
      empty: false,
    });
    expect(signInLayout(p({ sso: true, password: true }))).toMatchObject({
      sso: true,
      password: true,
      divider: true,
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
    expect(providerSignInError("sso_access_denied")).toBe("SSO sign-in was cancelled.");
    expect(providerSignInError("sso_exchange_failed")).toBe("SSO sign-in could not be completed. Try again.");
    expect(providerSignInError("sso_not_configured")).toBe("SSO sign-in is not configured on this server.");
    expect(providerSignInError("sso_not_allowed")).toContain("SSO allowlist");
    expect(providerSignInError("not_invited")).toBeUndefined();
  });
});
