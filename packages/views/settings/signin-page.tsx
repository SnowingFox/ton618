import * as React from "react";
import { ArrowLeft, ArrowUpRight, Check, ExternalLink, KeyRound, Mail, Monitor, Moon, Sun } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  queryKeys,
  resolveThemeMode,
  useApi,
  useAuthProviders,
  useCore,
  usePasswordLogin,
  useStartEmailOtp,
  usePlatform,
  useThemeStore,
  useVerifyEmailOtp,
} from "@ton618/core";
import { IconButton,  BayerDitherCanvas,
  Button,
  DotGridLoader,
  GitHubLogo,
  GoogleLogo,
  IconTile,
  Input,
  Label,
  Pill,
  Skeleton,
  Ton618Mark,
  buttonVariants,
  cn,
} from "@ton618/ui";
import { signInErrorMessage } from "./github-model";
import { SIGNIN_DOCS_URL, providerSignInError, signInLayout } from "./signin-model";
import { MockSignInPanel } from "../devtool/mock-signin-panel";
import { LocalDevSkip } from "./local-dev-skip";

function resolveSignInError(code: string | null | undefined): string | null {
  if (!code) return null;
  const own = providerSignInError(code);
  return own === undefined ? signInErrorMessage(code) : own;
}

/**
 * /signin: two-column TON 618 sign-in surface. GitHub and Google are the two equal choices
 * (GitHub first); the 6-digit email code form appears only when the server offers it
 * (TON618_EMAIL_SIGNIN, see signInLayout), and the username + password form only with
 * TON618_PASSWORD_SIGNIN (a testing convenience). `desktop_nonce` hands the session to the desktop
 * app through every method.
 */
export function SignInPage(): React.JSX.Element {
  const api = useApi();
  const { queryClient } = useCore();
  const location = useLocation();
  const navigate = useNavigate();

  const params = React.useMemo(
    () => new URLSearchParams(location.search),
    [location.search],
  );
  const urlError = resolveSignInError(params.get("error"));
  const returnTo = params.get("return") || "/";
  const desktopNonce = params.get("desktop_nonce")?.trim() || undefined;
  // TON-190: inside the desktop app, password and email-code sign-in finish in the app (one-time
  // nonce + code exchange, same as the browser hand-off); GitHub/Google go through the browser.
  const desktopAuth = usePlatform().desktopAuth;
  const inApp = !desktopNonce && Boolean(desktopAuth?.beginInAppSignIn && desktopAuth.completeInAppSignIn);
  const inAppNonce = async (): Promise<string | undefined> =>
    inApp ? await desktopAuth!.beginInAppSignIn!() : desktopNonce;

  const providers = useAuthProviders({ retry: false });
  const startOtp = useStartEmailOtp();
  const verifyOtp = useVerifyEmailOtp();
  const passwordLogin = usePasswordLogin();

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const resolvedTheme = resolveThemeMode(themeMode);

  const [step, setStep] = React.useState<"email" | "code">("email");
  const [email, setEmail] = React.useState("");
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [code, setCode] = React.useState("");
  const [cooldown, setCooldown] = React.useState(0);
  const [formError, setFormError] = React.useState<string | null>(null);
  const [desktopHandoffUrl, setDesktopHandoffUrl] = React.useState<string | null>(null);

  const codeInputRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setInterval(() => {
      setCooldown((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [cooldown]);

  React.useEffect(() => {
    if (step === "code") {
      codeInputRef.current?.focus();
    }
  }, [step]);

  const toggleTheme = () => {
    setThemeMode(resolvedTheme === "dark" ? "light" : "dark");
  };

  const layout = signInLayout(providers.data);
  const hasGitHub = layout.github;
  const hasGoogle = layout.google;
  const hasEmail = layout.email;
  const hasPassword = layout.password;
  const hasOAuth = hasGitHub || hasGoogle;
  const isDevLogEmail = layout.devLogNote;

  const handleSendCode = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = email.trim();
    if (!trimmed) {
      setFormError("Enter your email address.");
      return;
    }
    setFormError(null);
    startOtp.mutate(trimmed, {
      onSuccess: (res) => {
        setEmail(trimmed);
        setCode("");
        setCooldown(Math.max(1, res.cooldownSeconds || 60));
        setStep("code");
      },
      onError: (err) => {
        setFormError(err.message);
      },
    });
  };

  const handleResendCode = () => {
    const trimmed = email.trim();
    if (!trimmed || cooldown > 0 || startOtp.isPending) return;
    setFormError(null);
    startOtp.mutate(trimmed, {
      onSuccess: (res) => {
        setCooldown(Math.max(1, res.cooldownSeconds || 60));
      },
      onError: (err) => {
        setFormError(err.message);
      },
    });
  };

  const finishSignIn = async (res: { desktopUrl?: string; return?: string }) => {
    if (res.desktopUrl && inApp) {
      const done = await desktopAuth!.completeInAppSignIn!(res.desktopUrl);
      if (!done.ok) {
        setFormError(done.error ?? "Sign-in failed. Try again.");
        return;
      }
      // The app reloads or leaves /signin once its session changes (DesktopAuthSync).
      queryClient.removeQueries({ queryKey: queryKeys.auth.me() });
      await queryClient.invalidateQueries();
      navigate(returnTo && returnTo !== "/signin" ? returnTo : "/", { replace: true });
      return;
    }
    if (res.desktopUrl) {
      setDesktopHandoffUrl(res.desktopUrl);
      window.location.href = res.desktopUrl;
      return;
    }
    queryClient.removeQueries({ queryKey: queryKeys.auth.me() });
    await queryClient.invalidateQueries({ queryKey: ["auth"] });
    const next = res.return && res.return !== "/signin" ? res.return : "/";
    // A server route (e.g. the GitHub connect handoff a desktop-started connection opens
    // in this browser) needs a real navigation, not an in-app route change.
    if (next.startsWith("/api/")) window.location.assign(next);
    else navigate(next, { replace: true });
  };

  const handlePasswordSignIn = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!username.trim() || !password) {
      setFormError("Enter your username and password.");
      return;
    }
    setFormError(null);
    let nonce: string | undefined;
    try {
      nonce = await inAppNonce();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Sign-in failed. Try again.");
      return;
    }
    passwordLogin.mutate(
      { username: username.trim(), password, desktopNonce: nonce, return: returnTo },
      {
        onSuccess: (res) => {
          setPassword("");
          void finishSignIn(res);
        },
        onError: (err) => setFormError(err.message),
      },
    );
  };

  const handleVerifyCode = async (e: React.FormEvent) => {
    e.preventDefault();
    const digits = code.replace(/\D/g, "").slice(0, 6);
    if (digits.length !== 6) {
      setFormError("Enter the 6-digit code from your email.");
      return;
    }
    setFormError(null);
    let nonce: string | undefined;
    try {
      nonce = await inAppNonce();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Sign-in failed. Try again.");
      return;
    }
    verifyOtp.mutate(
      {
        email: email.trim(),
        code: digits,
        desktopNonce: nonce,
        return: returnTo,
      },
      {
        onSuccess: (res) => void finishSignIn(res),
        onError: (err) => {
          setFormError(err.message);
        },
      },
    );
  };

  const displayError = formError ?? urlError;

  return (
    <div className="relative flex min-h-dvh w-full bg-bg text-foreground">
      {/* Top-left light/dark toggle, on the form column so it never sits on the art panel */}
      <div className="absolute top-4 left-4 z-20 sm:top-5 sm:left-5">
        <IconButton
          type="button"
          variant="ghost"
          size="icon-sm"
          onClick={toggleTheme}
          label={
            resolvedTheme === "dark" ? "Switch to light mode" : "Switch to dark mode"
          }
          className="text-muted-foreground-1 hover:text-foreground"
        >
          {resolvedTheme === "dark" ? (
            <Sun className="size-3.5" />
          ) : (
            <Moon className="size-3.5" />
          )}
        </IconButton>
      </div>

      {/* Left column: crisp monochrome auth form */}
      <main className="flex flex-1 flex-col items-center justify-center px-6 py-16 lg:w-[46%] lg:flex-none xl:w-[44%]">
        <div className="flex w-full max-w-[360px] flex-col gap-7">
          {/* Brand header */}
          <div className="flex flex-col gap-4">
            <div className="flex items-center justify-between gap-2">
              <Ton618Mark size={28} className="text-foreground" />
              {desktopNonce && (
                <Pill tone="outline">
                  <Monitor />
                  <span>Signing in to TON 618 Desktop</span>
                </Pill>
              )}
            </div>
            <div className="flex flex-col gap-1">
              <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                Sign in to TON 618
              </h1>
              <p className="text-caption text-muted-foreground-2">
                {desktopHandoffUrl
                  ? "Authentication complete. Returning to the desktop app."
                  : step === "code"
                    ? `We sent a 6-digit verification code to ${email}.`
                    : "Supermassive workspace for local and cloud coding agents."}
              </p>
            </div>
          </div>

          {desktopHandoffUrl ? (
            <div className="flex flex-col gap-4 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-5 shadow-card">
              <div className="flex items-start gap-3">
                <IconTile>
                  <Check />
                </IconTile>
                <div className="flex min-w-0 flex-col gap-1">
                  <p className="text-label font-medium text-foreground">
                    Ready to open TON 618 Desktop
                  </p>
                  <p className="text-caption text-muted-foreground-2">
                    Your browser should hand off automatically. If the app did not
                    open, click below.
                  </p>
                </div>
              </div>
              <a
                href={desktopHandoffUrl}
                className={buttonVariants({
                  variant: "plate",
                  size: "lg",
                  className: "w-full",
                })}
              >
                <ExternalLink className="size-4" />
                <span>Open TON 618 Desktop</span>
              </a>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="w-full text-muted-foreground-1"
                onClick={() => {
                  setDesktopHandoffUrl(null);
                  setStep("email");
                  setCode("");
                }}
              >
                Use a different account
              </Button>
            </div>
          ) : providers.isLoading ? (
            <SignInFormSkeleton />
          ) : layout.empty ? (
            <NoSignInMethods />
          ) : (
            <div className="flex flex-col gap-5">
              {/* OAuth providers */}
              {hasOAuth && step === "email" && (
                <div className="flex flex-col gap-2">
                  {hasGitHub && (
                    <a
                      href={api.githubLoginUrl(returnTo, desktopNonce)}
                      onClick={
                        inApp
                          ? (e) => {
                              e.preventDefault();
                              void desktopAuth!.startBrowserSignIn();
                            }
                          : undefined
                      }
                      className={buttonVariants({
                        variant: "outline",
                        size: "lg",
                        className: "w-full",
                      })}
                    >
                      <GitHubLogo className="size-4" />
                      <span>Continue with GitHub</span>
                    </a>
                  )}
                  {hasGoogle && (
                    <a
                      href={api.googleLoginUrl(returnTo, desktopNonce)}
                      onClick={
                        inApp
                          ? (e) => {
                              e.preventDefault();
                              void desktopAuth!.startBrowserSignIn();
                            }
                          : undefined
                      }
                      className={buttonVariants({
                        variant: "outline",
                        size: "lg",
                        className: "w-full",
                      })}
                    >
                      <GoogleLogo className="size-4" />
                      <span>Continue with Google</span>
                    </a>
                  )}
                </div>
              )}

              {/* Divider */}
              {layout.divider && step === "email" && (
                <div className="flex items-center gap-3" role="separator">
                  <div className="h-[0.5px] flex-1 bg-border-2" />
                  <span className="text-micro tracking-wide text-muted-foreground-3 uppercase">
                    or
                  </span>
                  <div className="h-[0.5px] flex-1 bg-border-2" />
                </div>
              )}

              {/* Username + password (TON618_PASSWORD_SIGNIN: a testing convenience) */}
              {hasPassword && step === "email" && (
                <form onSubmit={(e) => void handlePasswordSignIn(e)} className="flex flex-col gap-3">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="signin-username" className="text-caption text-muted-foreground-1">
                      Username or email
                    </Label>
                    <Input
                      id="signin-username"
                      type="text"
                      autoComplete="username"
                      autoCapitalize="none"
                      spellCheck={false}
                      value={username}
                      onChange={(e) => {
                        setUsername(e.target.value);
                        if (formError) setFormError(null);
                      }}
                      className="h-[var(--h-control-lg)] px-3 text-body"
                      required
                    />
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="signin-password" className="text-caption text-muted-foreground-1">
                      Password
                    </Label>
                    <Input
                      id="signin-password"
                      type="password"
                      autoComplete="current-password"
                      value={password}
                      onChange={(e) => {
                        setPassword(e.target.value);
                        if (formError) setFormError(null);
                      }}
                      className="h-[var(--h-control-lg)] px-3 text-body"
                      required
                    />
                  </div>
                  <Button
                    type="submit"
                    variant="plate"
                    size="lg"
                    className="w-full"
                    disabled={passwordLogin.isPending || !username.trim() || !password}
                  >
                    {passwordLogin.isPending ? (
                      <>
                        <DotGridLoader size={12} label="Signing in" />
                        <span>Signing in…</span>
                      </>
                    ) : (
                      <span>Sign in</span>
                    )}
                  </Button>
                  <p className="text-micro text-muted-foreground-2">
                    Test sign-in. Accounts are set up by whoever runs this server.
                  </p>
                </form>
              )}

              {/* Email OTP Flow */}
              {hasEmail && step === "email" && (
                <form onSubmit={handleSendCode} className="flex flex-col gap-3">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="signin-email" className="text-caption text-muted-foreground-1">
                      Email address
                    </Label>
                    <Input
                      id="signin-email"
                      type="email"
                      autoComplete="email"
                      placeholder="you@company.com"
                      value={email}
                      onChange={(e) => {
                        setEmail(e.target.value);
                        if (formError) setFormError(null);
                      }}
                      className="h-[var(--h-control-lg)] px-3 text-body"
                      required
                    />
                  </div>
                  <Button
                    type="submit"
                    variant="plate"
                    size="lg"
                    className="w-full"
                    disabled={startOtp.isPending || !email.trim()}
                  >
                    {startOtp.isPending ? (
                      <>
                        <DotGridLoader size={12} label="Sending code" />
                        <span>Sending code…</span>
                      </>
                    ) : (
                      <>
                        <Mail className="size-4" />
                        <span>Continue with email</span>
                      </>
                    )}
                  </Button>
                  {isDevLogEmail && (
                    <p className="text-micro text-muted-foreground-2">
                      Local dev mode: your 6-digit code is printed in the server log.
                    </p>
                  )}
                </form>
              )}

              {hasEmail && step === "code" && (
                <form onSubmit={(e) => void handleVerifyCode(e)} className="flex flex-col gap-4">
                  <div className="flex items-center justify-between gap-2 rounded-md bg-section px-3 py-2 text-caption">
                    <span className="truncate font-medium text-foreground">{email}</span>
                    <Button variant="ghost"
                      type="button"
                      onClick={() => {
                        setStep("email");
                        setCode("");
                        setFormError(null);
                      }}
                      className="inline-flex shrink-0 cursor-pointer items-center gap-1 text-micro font-medium text-muted-foreground-1 transition-colors hover:text-foreground"
                    >
                      <ArrowLeft className="size-3" />
                      <span>Change</span>
                    </Button>
                  </div>

                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="signin-otp" className="text-caption text-muted-foreground-1">
                      6-digit verification code
                    </Label>
                    <Input
                      ref={codeInputRef}
                      id="signin-otp"
                      type="text"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      maxLength={6}
                      placeholder="000000"
                      value={code}
                      onChange={(e) => {
                        const next = e.target.value.replace(/\D/g, "").slice(0, 6);
                        setCode(next);
                        if (formError) setFormError(null);
                      }}
                      className="h-[var(--h-control-lg)] text-center font-mono text-title-sm tracking-[0.35em] tabular-nums"
                      required
                    />
                  </div>

                  <Button
                    type="submit"
                    variant="plate"
                    size="lg"
                    className="w-full"
                    disabled={verifyOtp.isPending || code.length !== 6}
                  >
                    {verifyOtp.isPending ? (
                      <>
                        <DotGridLoader size={12} label="Verifying" />
                        <span>Verifying…</span>
                      </>
                    ) : (
                      <span>Verify & sign in</span>
                    )}
                  </Button>

                  <div className="flex items-center justify-between text-caption text-muted-foreground-2">
                    <span>Didn&apos;t receive a code?</span>
                    {cooldown > 0 ? (
                      <span className="font-mono text-micro tabular-nums">
                        Resend in {String(cooldown).padStart(2, "0")}s
                      </span>
                    ) : (
                      <Button variant="ghost"
                        type="button"
                        disabled={startOtp.isPending}
                        onClick={handleResendCode}
                        className="cursor-pointer font-medium text-foreground underline-offset-4 hover:underline disabled:opacity-50"
                      >
                        {startOtp.isPending ? "Sending…" : "Resend code"}
                      </Button>
                    )}
                  </div>

                  {isDevLogEmail && (
                    <p className="text-micro text-muted-foreground-2">
                      Local dev mode: your 6-digit code is printed in the server log.
                    </p>
                  )}
                </form>
              )}

              {/* Reserved error slot to avoid layout shift */}
              <p
                role="alert"
                className={cn(
                  "-mt-2 min-h-[1lh] text-micro text-destructive",
                  !displayError && "opacity-0 select-none",
                )}
              >
                {displayError || " "}
              </p>
            </div>
          )}
          {!desktopHandoffUrl && <LocalDevSkip />}
          {!desktopHandoffUrl && <MockSignInPanel />}
        </div>
      </main>

      {/* Right column: always-dark editorial panel. Scoping `dark` here makes every
          token inside resolve to the obsidian theme in both light and dark mode. */}
      <aside className="dark relative hidden flex-1 flex-col items-center justify-center overflow-hidden bg-bg px-12 text-foreground select-none lg:flex">
        <BayerDitherCanvas
          from={0.7}
          to={0.04}
          slant={0.35}
          cell={3}
          className="inset-0 size-full text-foreground/[0.09]"
        />
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 bg-[radial-gradient(ellipse_55%_45%_at_50%_50%,var(--bg)_20%,transparent_100%)] opacity-90"
        />

        <div className="relative z-10 flex max-w-md flex-col items-center gap-7 text-center">
          <div className="flex size-16 items-center justify-center rounded-2xl bg-card shadow-sheet ring-[0.5px] ring-border-2">
            <Ton618Mark size={32} className="text-foreground" />
          </div>
          <div className="flex flex-col items-center gap-3">
            <span className="text-micro font-medium tracking-[0.22em] text-muted-foreground-2 uppercase">
              TON 618
            </span>
            <h2 className="text-display-sm font-semibold tracking-[-0.03em] text-balance text-foreground">
              Supermassive workspace for coding agents
            </h2>
            <p className="max-w-sm text-label text-balance text-muted-foreground-1">
              Orchestrate Claude Code, Codex, and OpenCode across local worktrees and
              instant Cloud sandboxes with zero model markup.
            </p>
          </div>
          <div className="flex flex-wrap items-center justify-center gap-1.5">
            <Pill tone="outline" className="text-muted-foreground-1">
              Bring your subscriptions
            </Pill>
            <Pill tone="outline" className="text-muted-foreground-1">
              Local + Cloud
            </Pill>
            <Pill tone="outline" className="text-muted-foreground-1">
              Shared Skills &amp; MCP
            </Pill>
          </div>
        </div>
      </aside>
    </div>
  );
}

/** Same footprint as the loaded page in its usual shape: two provider buttons + error slot. */
function SignInFormSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-5" aria-hidden="true">
      <div className="flex flex-col gap-2">
        <Skeleton className="h-[var(--h-control-lg)] w-full rounded-lg" />
        <Skeleton className="h-[var(--h-control-lg)] w-full rounded-lg" />
      </div>
      <div className="-mt-2 min-h-[1lh] text-micro" />
    </div>
  );
}

/** The server offers no way to sign in (no GitHub App or OAuth app, no Google, email off). */
function NoSignInMethods(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-4 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-5 shadow-card">
      <div className="flex items-start gap-3">
        <IconTile>
          <KeyRound />
        </IconTile>
        <div className="flex min-w-0 flex-col gap-1">
          <p className="text-label font-medium text-foreground">No sign-in methods yet</p>
          <p className="text-caption text-muted-foreground-2">
            This server has neither GitHub nor Google sign-in turned on yet. Whoever runs it
            adds a GitHub App or Google OAuth client to its configuration; the guide shows how.
          </p>
        </div>
      </div>
      <a
        href={SIGNIN_DOCS_URL}
        target="_blank"
        rel="noreferrer"
        className={buttonVariants({ variant: "outline", size: "sm", className: "self-start" })}
      >
        <span>How to set up sign-in</span>
        <ArrowUpRight className="size-3.5" />
      </a>
    </div>
  );
}
