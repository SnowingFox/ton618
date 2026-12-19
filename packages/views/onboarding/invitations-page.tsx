import * as React from "react";
import { ArrowRight, Building2, Check, Mail, X } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  useAcceptInvitation,
  useAuthMe,
  useCore,
  useDeclineInvitation,
  useLogout,
  usePendingInvitations,
} from "@galaxia/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  Pill,
  Skeleton,
  cn,
  toast,
} from "@galaxia/ui";
import {
  BARE_PANEL_CLASS,
  BareRouteBackdrop,
  BareRouteTopBar,
  StepHeader,
} from "./bare-route-chrome";

export const DISMISSED_INVITES_STORAGE_KEY = "galaxia.dismissedInvites";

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
      <BareRouteBackdrop />

      {/* Minimal top chrome */}
      <BareRouteTopBar onSignOut={handleSignOut} signingOut={logout.isPending} />

      {/* Centered invitation panel */}
      <main className="relative z-10 flex flex-1 flex-col items-center justify-center px-3 pt-2 pb-8 sm:px-4 sm:py-10">
        <div className={cn(BARE_PANEL_CLASS, "max-w-[560px]")}>
          <div className="flex flex-col gap-5 px-5 pt-6 pb-6 sm:px-7 sm:pt-7">
            <div className="flex items-start gap-3.5">
              <IconTile size="lg" className="mt-0.5">
                <Mail />
              </IconTile>
              <StepHeader
                className="flex-1"
                title="Workspace invitations"
                description={
                  me.data?.email
                    ? `Pending invitations for ${me.data.email}. Join a team workspace or continue to your own.`
                    : "Join a team workspace, or continue to your own."
                }
              />
            </div>

            <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2">
              {pendingQuery.isLoading ? (
                <InvitationListSkeleton />
              ) : pendingQuery.isError ? (
                <div className="px-4 py-8 text-center text-caption text-destructive">
                  {pendingQuery.error?.message || "Could not load invitations."}
                </div>
              ) : invitations.length === 0 ? (
                <div className="flex flex-col items-center gap-1.5 bg-section px-4 py-10 text-center">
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
                        isHighlighted && "bg-secondary/50",
                      )}
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <IconTile>
                          <Building2 />
                        </IconTile>
                        <div className="flex min-w-0 flex-col gap-0.5">
                          <div className="flex min-w-0 items-center gap-2">
                            <span className="truncate text-label font-medium text-foreground">
                              {inv.workspaceName}
                            </span>
                            <Pill tone="neutral" className="capitalize">
                              {inv.role}
                            </Pill>
                          </div>
                          <p className="truncate text-caption text-muted-foreground-2">
                            {inv.invitedByName
                              ? `Invited by ${inv.invitedByName}`
                              : `Invited to ${inv.workspaceSlug}`}
                            {" · "}
                            Expires {formatShortDate(inv.expiresAt)}
                          </p>
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center justify-end gap-1.5">
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          disabled={Boolean(busyId)}
                          onClick={() => handleDecline(inv.id, inv.workspaceName)}
                          className="text-muted-foreground-1 hover:text-foreground"
                        >
                          <X className="size-3.5" />
                          <span>Decline</span>
                        </Button>
                        <Button
                          type="button"
                          variant="plate"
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
          </div>

          <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 px-5 py-3.5 sm:flex-row sm:items-center sm:justify-between sm:px-7">
            <span className="text-caption text-muted-foreground-2">
              You can switch workspaces anytime from the sidebar.
            </span>
            <Button
              type="button"
              variant={invitations.length === 0 ? "default" : "ghost"}
              onClick={handleContinueOwnWorkspace}
              className={cn(
                "self-end sm:self-auto",
                invitations.length > 0 && "-mr-2.5 text-muted-foreground-1 hover:text-foreground",
              )}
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
    <div className="flex flex-col divide-y-[0.5px] divide-border-1" aria-hidden="true">
      {[0, 1].map((idx) => (
        <div
          key={idx}
          className="flex items-center justify-between gap-4 px-4 py-3.5"
        >
          <div className="flex flex-1 items-center gap-3">
            <Skeleton className="size-8 rounded-md" />
            <div className="flex flex-1 flex-col gap-1.5">
              <Skeleton className="h-3.5 w-36 rounded-[3px]" />
              <Skeleton className="h-3 w-48 rounded-[3px]" />
            </div>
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
