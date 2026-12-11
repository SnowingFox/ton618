import * as React from "react";
import { ArrowLeft, Check, ExternalLink, Mail, Monitor, Moon, Sun } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  queryKeys,
  resolveThemeMode,
  useApi,
  useAuthProviders,
  useCore,
  useStartEmailOtp,
  useThemeStore,
  useVerifyEmailOtp,
} from "@ton618/core";
import {
  BayerDitherCanvas,
  Button,
  DotGridLoader,
  GitHubLogo,
  GoogleLogo,
  Input,
  Label,
  Skeleton,
  Ton618Mark,
  buttonVariants,
  cn,
} from "@ton618/ui";
import { signInErrorMessage } from "./github-model";
import { MockSignInPanel } from "../devtool/mock-signin-panel";

function resolveSignInError(code: string | null | undefined): string | null {
  switch (code) {
    case null:
    case undefined:
    case "":
      return null;
    case "google_access_denied":
      return "Google sign-in was cancelled.";
    case "google_exchange_failed":
      return "Google sign-in could not be completed. Try again.";
    case "google_not_configured":
      return "Google sign-in is not configured on this server.";
    case "provision_failed":
      return "Could not create your workspace account. Try again.";
    case "session_failed":
      return "Could not start a session. Try again.";
    default:
      return signInErrorMessage(code);
  }
}

/**
 * /signin: Two-column TON 618 sign-in surface with GitHub/Google OAuth,
 * 6-digit Email OTP verification, and Desktop deep-link handoff support.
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

  const providers = useAuthProviders({ retry: false });
  const startOtp = useStartEmailOtp();
  const verifyOtp = useVerifyEmailOtp();

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const resolvedTheme = resolveThemeMode(themeMode);

  const [step, setStep] = React.useState<"email" | "code">("email");
  const [email, setEmail] = React.useState("");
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

  const hasGitHub = Boolean(providers.data?.github);
  const hasGoogle = Boolean(providers.data?.google);
  const hasEmail = providers.data?.email !== false;
  const hasOAuth = hasGitHub || hasGoogle;
  const isDevLogEmail = providers.data?.emailProvider === "dev_log";
  const hasAnyProvider = hasOAuth || hasEmail;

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

  const handleVerifyCode = (e: React.FormEvent) => {
    e.preventDefault();
    const digits = code.replace(/\D/g, "").slice(0, 6);
    if (digits.length !== 6) {
      setFormError("Enter the 6-digit code from your email.");
      return;
    }
    setFormError(null);
    verifyOtp.mutate(
      {
        email: email.trim(),
        code: digits,
        desktopNonce,
        return: returnTo,
      },
      {
        onSuccess: async (res) => {
          if (res.desktopUrl) {
            setDesktopHandoffUrl(res.desktopUrl);
            window.location.href = res.desktopUrl;
            return;
          }
          queryClient.removeQueries({ queryKey: queryKeys.auth.me() });
          await queryClient.invalidateQueries({ queryKey: ["auth"] });
          const next = res.return && res.return !== "/signin" ? res.return : "/";
          navigate(next, { replace: true });
        },
        onError: (err) => {
          setFormError(err.message);
        },
      },
    );
  };

  const displayError = formError ?? urlError;

  return (
    <div className="relative flex min-h-dvh w-full bg-background text-foreground">
      {/* Top-right light/dark toggle */}
      <div className="fixed top-4 right-4 z-20">
        <Button
          type="button"
          variant="outline"
          size="icon-sm"
          onClick={toggleTheme}
          aria-label={
            resolvedTheme === "dark" ? "Switch to light mode" : "Switch to dark mode"
          }
          className="bg-card/85 backdrop-blur-sm"
        >
          {resolvedTheme === "dark" ? (
            <Sun className="size-3.5" />
          ) : (
            <Moon className="size-3.5" />
          )}
        </Button>
      </div>

      {/* Left column: crisp monochrome auth form */}
      <main className="flex flex-1 flex-col items-center justify-center px-6 py-12 lg:w-[46%] lg:flex-none xl:w-[44%]">
        <div className="flex w-full max-w-[380px] flex-col gap-6">
          {/* Brand header */}
          <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <Ton618Mark size={30} className="text-foreground" />
              {desktopNonce && (
                <span className="inline-flex items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-secondary/70 px-2.5 py-1 text-micro font-medium text-foreground">
                  <Monitor className="size-3 text-muted-foreground-1" />
                  <span>Signing in to TON 618 Desktop</span>
                </span>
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
                <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-success/15 text-success">
                  <Check className="size-4" />
                </span>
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
                  variant: "default",
                  className: "h-10 w-full",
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
          ) : !hasAnyProvider ? (
            <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-5 text-caption text-muted-foreground-2 shadow-card">
              No sign-in providers are configured on this server yet. The owner can run{" "}
              <code className="font-mono text-foreground">ton github-app create</code> or
              configure email / Google OAuth on the server.
            </div>
          ) : (
            <div className="flex flex-col gap-5">
              {/* OAuth providers */}
              {hasOAuth && step === "email" && (
                <div className="flex flex-col gap-2.5">
                  {hasGitHub && (
                    <a
                      href={api.githubLoginUrl(returnTo, desktopNonce)}
                      className={buttonVariants({
                        variant: "outline",
                        className: "h-10 w-full justify-center gap-2.5 font-medium",
                      })}
                    >
                      <GitHubLogo className="size-4" />
                      <span>Continue with GitHub</span>
                    </a>
                  )}
                  {hasGoogle && (
                    <a
                      href={api.googleLoginUrl(returnTo, desktopNonce)}
                      className={buttonVariants({
                        variant: "outline",
                        className: "h-10 w-full justify-center gap-2.5 font-medium",
                      })}
                    >
                      <GoogleLogo className="size-4" />
                      <span>Continue with Google</span>
                    </a>
                  )}
                </div>
              )}

              {/* Divider */}
              {hasOAuth && hasEmail && step === "email" && (
                <div className="relative flex items-center">
                  <div className="h-[0.5px] flex-1 bg-border-2" />
                  <span className="px-3 text-micro text-muted-foreground-2">
                    or continue with email
                  </span>
                  <div className="h-[0.5px] flex-1 bg-border-2" />
                </div>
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
                      className="h-10"
                      required
                    />
                  </div>
                  <Button
                    type="submit"
                    variant="default"
                    className="h-10 w-full"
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
                    <p className="text-center text-micro text-muted-foreground-2">
                      Local dev mode: check server logs for your 6-digit code
                    </p>
                  )}
                </form>
              )}

              {hasEmail && step === "code" && (
                <form onSubmit={handleVerifyCode} className="flex flex-col gap-4">
                  <div className="flex items-center justify-between gap-2 rounded-md border-[0.5px] border-border-1 bg-section px-3 py-2 text-caption">
                    <span className="truncate font-medium text-foreground">{email}</span>
                    <button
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
                    </button>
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
                      className="h-11 text-center font-mono text-title-sm tracking-[0.35em] tabular-nums"
                      required
                    />
                  </div>

                  <Button
                    type="submit"
                    variant="default"
                    className="h-10 w-full"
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
                      <button
                        type="button"
                        disabled={startOtp.isPending}
                        onClick={handleResendCode}
                        className="cursor-pointer font-medium text-foreground underline-offset-4 hover:underline disabled:opacity-50"
                      >
                        {startOtp.isPending ? "Sending…" : "Resend code"}
                      </button>
                    )}
                  </div>

                  {isDevLogEmail && (
                    <p className="text-center text-micro text-muted-foreground-2">
                      Local dev mode: check server logs for your 6-digit code
                    </p>
                  )}
                </form>
              )}

              {/* Reserved error slot to avoid layout shift */}
              <p
                role="alert"
                className={cn(
                  "min-h-[1lh] text-center text-micro text-destructive",
                  !displayError && "opacity-0 select-none",
                )}
              >
                {displayError || " "}
              </p>
            </div>
          )}
          {!desktopHandoffUrl && <MockSignInPanel />}
        </div>
      </main>

      {/* Right column: Obsidian Bayer-dithered editorial panel */}
      <aside className="relative hidden flex-1 flex-col items-center justify-center overflow-hidden border-l-[0.5px] border-border-1 bg-[#0b0b0d] px-12 text-zinc-100 select-none lg:flex">
        <BayerDitherCanvas
          from={0.85}
          to={0.05}
          slant={0.35}
          cell={3}
          className="inset-0 size-full text-zinc-100/[0.11]"
        />
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 bg-gradient-to-t from-[#0b0b0d]/85 via-transparent to-[#0b0b0d]/35"
        />

        <div className="relative z-10 flex max-w-md flex-col items-center gap-6 text-center">
          <div className="flex size-16 items-center justify-center rounded-2xl border border-white/12 bg-black/50 shadow-sheet backdrop-blur-sm">
            <Ton618Mark size={34} className="text-zinc-100" />
          </div>
          <div className="flex flex-col items-center gap-2.5">
            <span className="font-mono text-micro tracking-[0.22em] text-zinc-400 uppercase">
              TON 618
            </span>
            <h2 className="text-display-sm leading-tight font-medium tracking-[-0.03em] text-zinc-100">
              Supermassive workspace for coding agents
            </h2>
            <p className="max-w-sm text-label text-zinc-400">
              Orchestrate Claude Code, Codex, and OpenCode across local worktrees and
              instant cloud machines with zero model markup.
            </p>
          </div>
          <div className="mt-2 flex flex-wrap items-center justify-center gap-2 font-mono text-micro text-zinc-400">
            <span className="rounded-full border border-white/10 bg-white/[0.04] px-2.5 py-1">
              Bring your subscriptions
            </span>
            <span className="rounded-full border border-white/10 bg-white/[0.04] px-2.5 py-1">
              Local + Cloud machines
            </span>
            <span className="rounded-full border border-white/10 bg-white/[0.04] px-2.5 py-1">
              Shared Skills &amp; MCP
            </span>
          </div>
        </div>
      </aside>
    </div>
  );
}

function SignInFormSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-5" aria-hidden="true">
      <div className="flex flex-col gap-2.5">
        <Skeleton className="h-10 w-full rounded-md" />
        <Skeleton className="h-10 w-full rounded-md" />
      </div>
      <Skeleton className="h-3 w-full rounded-sm" />
      <div className="flex flex-col gap-3">
        <Skeleton className="h-10 w-full rounded-md" />
        <Skeleton className="h-10 w-full rounded-md" />
      </div>
    </div>
  );
}
