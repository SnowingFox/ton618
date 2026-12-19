import * as React from "react";
import { AlertTriangle, Check, ExternalLink, ShieldCheck, Terminal } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import { useApproveCliAuth, useAuthMe } from "@galaxia/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  Pill,
  Skeleton,
  GalaxiaWordmark,
  buttonVariants,
  cn,
} from "@galaxia/ui";
import {
  BARE_PANEL_CLASS,
  BareRouteBackdrop,
} from "../onboarding/bare-route-chrome";

interface ParsedCliCallback {
  callbackUrl: string;
  hostPort: string;
  state: string;
}

function parseCliAuthParams(
  search: string,
): { ok: true; data: ParsedCliCallback } | { ok: false; error: string } {
  const params = new URLSearchParams(search);
  const rawCallback = params.get("callback")?.trim() ?? "";
  const state = params.get("state")?.trim() ?? "";

  if (!rawCallback || !state) {
    return {
      ok: false,
      error: "This authorization link is missing its callback URL or state token. Re-run `galaxia login` in your terminal.",
    };
  }

  let parsed: URL;
  try {
    parsed = new URL(rawCallback);
  } catch {
    return {
      ok: false,
      error: "The CLI callback URL is malformed. Re-run `galaxia login` in your terminal.",
    };
  }

  if (parsed.protocol !== "http:" || parsed.username || parsed.password) {
    return {
      ok: false,
      error: "CLI authorization only allows plain http:// loopback callbacks.",
    };
  }

  const hostname = parsed.hostname.toLowerCase();
  if (hostname !== "localhost" && hostname !== "127.0.0.1" && hostname !== "::1" && hostname !== "[::1]") {
    return {
      ok: false,
      error: `Refusing non-loopback callback host "${parsed.hostname}". Only localhost or 127.0.0.1 is permitted.`,
    };
  }

  const hostPort = parsed.port ? `${parsed.hostname}:${parsed.port}` : parsed.hostname;
  return {
    ok: true,
    data: {
      callbackUrl: parsed.toString(),
      hostPort,
      state,
    },
  };
}

/**
 * /cli-auth: Human approval card for `galaxia login` loopback CLI authorization.
 */
export function CliAuthPage(): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();
  const me = useAuthMe();
  const approve = useApproveCliAuth();

  const parsed = React.useMemo(
    () => parseCliAuthParams(location.search),
    [location.search],
  );
  const [redirectUrl, setRedirectUrl] = React.useState<string | null>(null);

  const activeWorkspace = React.useMemo(() => {
    if (!me.data) return undefined;
    const id = me.data.activeWorkspaceId || me.data.workspaceId;
    return me.data.workspaces?.find((w) => w.id === id) ?? me.data.workspaces?.[0];
  }, [me.data]);

  const handleApprove = () => {
    if (!parsed.ok) return;
    approve.mutate(
      {
        state: parsed.data.state,
        callbackUrl: parsed.data.callbackUrl,
      },
      {
        onSuccess: (res) => {
          setRedirectUrl(res.redirectUrl);
          window.location.href = res.redirectUrl;
        },
      },
    );
  };

  return (
    <div className="relative flex min-h-dvh w-full flex-col items-center justify-center overflow-hidden bg-bg px-3 py-10 text-foreground sm:px-4">
      <BareRouteBackdrop />

      <div className={cn(BARE_PANEL_CLASS, "relative z-10 max-w-[460px] gap-5 p-5 sm:p-6")}>
        {/* Header */}
        <div className="flex items-center justify-between">
          <GalaxiaWordmark markSize={18} className="text-label" />
          <Pill tone="outline">
            <Terminal />
            <span>CLI login</span>
          </Pill>
        </div>

        {!parsed.ok ? (
          <div className="flex flex-col gap-4">
            <div className="flex items-start gap-2.5 rounded-[var(--radius-card)] bg-destructive-soft/60 px-3.5 py-3 text-caption text-destructive">
              <AlertTriangle className="mt-0.5 size-4 shrink-0" />
              <span>{parsed.error}</span>
            </div>
            <Button
              type="button"
              variant="outline"
              className="w-full"
              onClick={() => navigate("/new", { replace: true })}
            >
              Return to workspace
            </Button>
          </div>
        ) : redirectUrl ? (
          <div className="flex flex-col gap-4">
            <div className="flex items-start gap-3 rounded-[var(--radius-card)] bg-section p-4">
              <IconTile>
                <Check />
              </IconTile>
              <div className="flex min-w-0 flex-col gap-1">
                <p className="text-label font-medium text-foreground">
                  Authorized galaxia CLI
                </p>
                <p className="text-caption text-muted-foreground-2">
                  Redirecting credentials to{" "}
                  <code className="font-mono text-foreground">{parsed.data.hostPort}</code>.
                  You can return to your terminal.
                </p>
              </div>
            </div>
            <a
              href={redirectUrl}
              className={buttonVariants({ variant: "outline", className: "w-full" })}
            >
              <ExternalLink className="size-4" />
              <span>Complete redirect manually</span>
            </a>
          </div>
        ) : (
          <div className="flex flex-col gap-5">
            <div className="flex flex-col gap-1">
              <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                Authorize galaxia CLI
              </h1>
              <p className="text-caption text-muted-foreground-2">
                A local terminal is requesting a CLI session token for your Galaxia
                account. Confirm the loopback target matches your terminal.
              </p>
            </div>

            {/* Target details */}
            <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2">
              <div className="flex min-h-10 items-center justify-between gap-3 px-3.5 py-2.5 text-caption">
                <span className="text-muted-foreground-2">Local callback</span>
                <code className="rounded-[var(--radius-kbd)] bg-secondary px-1.5 py-0.5 font-mono text-micro font-medium text-foreground">
                  {parsed.data.hostPort}
                </code>
              </div>

              <div className="flex min-h-10 items-center justify-between gap-3 px-3.5 py-2.5 text-caption">
                <span className="text-muted-foreground-2">Account</span>
                {me.isLoading ? (
                  <Skeleton className="h-4 w-32 rounded-[3px]" />
                ) : (
                  <span className="truncate font-medium text-foreground">
                    {me.data?.email || me.data?.name || "Signed-in user"}
                  </span>
                )}
              </div>

              <div className="flex min-h-10 items-center justify-between gap-3 px-3.5 py-2.5 text-caption">
                <span className="text-muted-foreground-2">Active workspace</span>
                {me.isLoading ? (
                  <Skeleton className="h-4 w-28 rounded-[3px]" />
                ) : (
                  <span className="truncate font-medium text-foreground">
                    {activeWorkspace?.name || me.data?.workspaceId || "Default"}
                  </span>
                )}
              </div>
            </div>

            <div className="flex items-start gap-2 text-caption text-muted-foreground-2">
              <ShieldCheck className="mt-px size-3.5 shrink-0 text-muted-foreground-2" />
              <span>
                Only authorize if you just ran{" "}
                <code className="font-mono text-foreground">galaxia login</code> on this
                computer.
              </span>
            </div>

            {approve.error && (
              <p role="alert" className="text-micro text-destructive">
                {approve.error.message}
              </p>
            )}

            <div className="-mx-5 -mb-5 flex items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 px-5 py-3.5 sm:-mx-6 sm:-mb-6 sm:px-6">
              <Button
                type="button"
                variant="ghost"
                disabled={approve.isPending}
                onClick={() => navigate("/new", { replace: true })}
                className="text-muted-foreground-1 hover:text-foreground"
              >
                Cancel
              </Button>
              <Button
                type="button"
                variant="plate"
                disabled={approve.isPending}
                onClick={handleApprove}
              >
                {approve.isPending ? (
                  <>
                    <DotGridLoader size={12} label="Authorizing" />
                    <span>Authorizing…</span>
                  </>
                ) : (
                  <span>Authorize galaxia CLI</span>
                )}
              </Button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
