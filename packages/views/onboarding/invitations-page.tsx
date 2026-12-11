import * as React from "react";
import { ArrowRight, Building2, Check, LogOut, Mail, Moon, Sun, X } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  resolveThemeMode,
  useAcceptInvitation,
  useAuthMe,
  useCore,
  useDeclineInvitation,
  useLogout,
  usePendingInvitations,
  useThemeStore,
} from "@ton618/core";
import {
  Badge,
  BayerDitherCanvas,
  Button,
  DotGridLoader,
  Skeleton,
  Ton618Wordmark,
  cn,
  toast,
} from "@ton618/ui";

export const DISMISSED_INVITES_STORAGE_KEY = "ton618.dismissedInvites";

function formatShortDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

/**
 * /invitations: Full-screen pending workspace invitations accept/decline gate.
 */
export function InvitationsPage(): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();
  const { queryClient } = useCore();

  const me = useAuthMe();
  const pendingQuery = usePendingInvitations();
  const acceptMutation = useAcceptInvitation();
  const declineMutation = useDeclineInvitation();
  const logout = useLogout();

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const resolvedTheme = resolveThemeMode(themeMode);

  const highlightId = React.useMemo(
    () => new URLSearchParams(location.search).get("invite")?.trim() || "",
    [location.search],
  );

  const [busyId, setBusyId] = React.useState<string | null>(null);

  const invitations = React.useMemo(() => {
    const list = pendingQuery.data ?? [];
    if (!highlightId) return list;
    return [...list].sort((a, b) => {
      if (a.id === highlightId) return -1;
      if (b.id === highlightId) return 1;
      return 0;
    });
  }, [pendingQuery.data, highlightId]);

  const nextDestination = me.data?.onboardedAt ? "/new" : "/onboarding";

  const handleContinueOwnWorkspace = () => {
    try {
      sessionStorage.setItem(DISMISSED_INVITES_STORAGE_KEY, "1");
    } catch {
      // Ignore storage failures in restricted browsing contexts.
    }
    navigate(nextDestination, { replace: true });
  };

  const handleAccept = (id: string, workspaceName: string) => {
    setBusyId(id);
    acceptMutation.mutate(id, {
      onSuccess: () => {
        toast.success(`Joined ${workspaceName}`);
        navigate(nextDestination, { replace: true });
      },
      onError: (err) => {
        toast.error(err.message);
      },
      onSettled: () => {
        setBusyId(null);
      },
    });
  };

  const handleDecline = (id: string, workspaceName: string) => {
    setBusyId(id);
    declineMutation.mutate(id, {
      onSuccess: () => {
        toast.success(`Declined invitation to ${workspaceName}`);
      },
      onError: (err) => {
        toast.error(err.message);
      },
      onSettled: () => {
        setBusyId(null);
      },
    });
  };

  const handleSignOut = () => {
    logout.mutate(undefined, {
      onSettled: () => {
        queryClient.removeQueries({ queryKey: ["auth"] });
        navigate("/signin", { replace: true });
      },
    });
  };

  return (
    <div className="relative flex min-h-dvh w-full flex-col overflow-hidden bg-bg text-foreground">
      <BayerDitherCanvas
        from={0.22}
        to={0.0}
        slant={0.35}
        cell={3}
        className="inset-0 size-full text-foreground/[0.06]"
      />

      {/* Minimal top chrome */}
      <header className="relative z-10 flex h-14 shrink-0 items-center justify-between px-5 sm:px-8">
        <Ton618Wordmark markSize={18} />
        <div className="flex items-center gap-2">
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={() => setThemeMode(resolvedTheme === "dark" ? "light" : "dark")}
            aria-label={
              resolvedTheme === "dark" ? "Switch to light mode" : "Switch to dark mode"
            }
          >
            {resolvedTheme === "dark" ? (
              <Sun className="size-3.5" />
            ) : (
              <Moon className="size-3.5" />
            )}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={logout.isPending}
            onClick={handleSignOut}
            className="text-muted-foreground-1"
          >
            <LogOut className="size-3.5" />
            <span>Sign out</span>
          </Button>
        </div>
      </header>

      {/* Centered invitation card */}
      <main className="relative z-10 flex flex-1 flex-col items-center justify-center px-4 py-8">
        <div className="flex w-full max-w-[520px] flex-col gap-6 rounded-[var(--radius-panel)] border-[0.5px] border-card-hairline bg-card p-6 shadow-sheet sm:p-7">
          <div className="flex flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <span className="flex size-7 items-center justify-center rounded-md bg-secondary text-foreground">
                <Mail className="size-3.5" />
              </span>
              <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
                Workspace invitations
              </h1>
            </div>
            <p className="text-caption text-muted-foreground-2">
              {me.data?.email
                ? `Pending invitations for ${me.data.email}. Accept a team workspace or continue to your own.`
                : "Accept an invitation to join a team workspace, or continue to your own."}
            </p>
          </div>

          <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section">
            {pendingQuery.isLoading ? (
              <InvitationListSkeleton />
            ) : pendingQuery.isError ? (
              <div className="px-4 py-8 text-center text-caption text-destructive">
                {pendingQuery.error?.message || "Could not load invitations."}
              </div>
            ) : invitations.length === 0 ? (
              <div className="flex flex-col items-center gap-1.5 px-4 py-10 text-center">
                <Building2 className="size-5 text-muted-foreground-3" />
                <p className="text-label font-medium text-foreground">
                  No pending invitations
                </p>
                <p className="text-caption text-muted-foreground-2">
                  You&apos;re all caught up. Continue into your own workspace.
                </p>
              </div>
            ) : (
              invitations.map((inv) => {
                const isBusy = busyId === inv.id;
                const isHighlighted = highlightId === inv.id;
                return (
                  <div
                    key={inv.id}
                    className={cn(
                      "flex flex-col gap-3 px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between",
                      isHighlighted && "bg-card/80",
                    )}
                  >
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-label font-medium text-foreground">
                          {inv.workspaceName}
                        </span>
                        <Badge variant="secondary" className="capitalize">
                          {inv.role}
                        </Badge>
                      </div>
                      <p className="truncate text-micro text-muted-foreground-2">
                        {inv.invitedByName
                          ? `Invited by ${inv.invitedByName}`
                          : `Invited to ${inv.workspaceSlug}`}
                        {" · "}
                        Expires {formatShortDate(inv.expiresAt)}
                      </p>
                    </div>

                    <div className="flex shrink-0 items-center gap-2">
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        disabled={Boolean(busyId)}
                        onClick={() => handleDecline(inv.id, inv.workspaceName)}
                      >
                        <X className="size-3.5" />
                        <span>Decline</span>
                      </Button>
                      <Button
                        type="button"
                        variant="default"
                        size="sm"
                        disabled={Boolean(busyId)}
                        onClick={() => handleAccept(inv.id, inv.workspaceName)}
                      >
                        {isBusy && acceptMutation.isPending ? (
                          <DotGridLoader size={12} label="Accepting" />
                        ) : (
                          <Check className="size-3.5" />
                        )}
                        <span>Accept</span>
                      </Button>
                    </div>
                  </div>
                );
              })
            )}
          </div>

          <div className="flex items-center justify-between gap-3 border-t-[0.5px] border-border-1 pt-4">
            <span className="text-micro text-muted-foreground-2">
              You can switch workspaces anytime from the sidebar.
            </span>
            <Button
              type="button"
              variant={invitations.length === 0 ? "default" : "outline"}
              size="sm"
              onClick={handleContinueOwnWorkspace}
            >
              <span>Continue to my own workspace</span>
              <ArrowRight className="size-3.5" />
            </Button>
          </div>
        </div>
      </main>
    </div>
  );
}

function InvitationListSkeleton(): React.JSX.Element {
  return (
    <div className="divide-y-[0.5px] divide-border-1" aria-hidden="true">
      {[0, 1].map((idx) => (
        <div
          key={idx}
          className="flex items-center justify-between gap-4 px-4 py-3.5"
        >
          <div className="flex flex-1 flex-col gap-1.5">
            <Skeleton className="h-4 w-36 rounded-[3px]" />
            <Skeleton className="h-3 w-48 rounded-[3px]" />
          </div>
          <div className="flex items-center gap-2">
            <Skeleton className="h-[var(--button-height-sm)] w-16 rounded-md" />
            <Skeleton className="h-[var(--button-height-sm)] w-20 rounded-md" />
          </div>
        </div>
      ))}
    </div>
  );
}
