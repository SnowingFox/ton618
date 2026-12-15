import * as React from "react";
import { Globe, Laptop, LogOut, TerminalSquare } from "lucide-react";
import {
  Ton618ApiError,
  useAuthMe,
  useAuthSessions,
  useLogout,
  useRevokeAuthSession,
  useRevokeOtherAuthSessions,
  type AuthSession,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  SettingsCard,
  SettingsSection,
  Skeleton,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { LineStrut } from "../machines/machine-status";
import { useSkeletonCount } from "../machines/use-live-ui";
import { SettingsPageHeader } from "./settings-page-header";
import { sessionDeviceLabel, sortSessions } from "./sessions-model";

/**
 * Settings → Account: where you are signed in (browsers, the desktop app, `ton login`), with
 * Sign out per session and Sign out everywhere else (TON-118).
 */
export function AccountSettings(): React.JSX.Element {
  const me = useAuthMe();
  const signedIn = Boolean(me.data?.signedIn);
  const sessionsQuery = useAuthSessions({ enabled: signedIn });
  const revokeOthers = useRevokeOtherAuthSessions();
  const [confirmOthers, setConfirmOthers] = React.useState(false);

  const sessions = React.useMemo(() => sortSessions(sessionsQuery.data ?? []), [sessionsQuery.data]);
  const others = sessions.filter((s) => !s.current).length;
  const loading = me.isLoading || (signedIn && sessionsQuery.isLoading);
  const skeletons = useSkeletonCount("account-sessions", sessionsQuery.data ? sessions.length : undefined, 2, 6);

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Account" description="Where you're signed in." />

      <SettingsSection
        title="Sessions"
        count={!loading && signedIn && sessions.length > 0 ? sessions.length : undefined}
        description="Sign out a browser, the desktop app or the CLI you no longer use."
        action={
          signedIn ? (
            <Button
              size="xs"
              variant="outline"
              disabled={loading || others === 0 || revokeOthers.isPending}
              onClick={() => setConfirmOthers(true)}
            >
              Sign out everywhere else
            </Button>
          ) : undefined
        }
      >
        <SettingsCard>
          {loading ? (
            Array.from({ length: skeletons }, (_, i) => <SessionRowSkeleton key={i} />)
          ) : !signedIn ? (
            <p className="px-4 py-6 text-center text-caption text-muted-foreground-2">
              This server runs in local mode. There are no sign-in sessions to manage.
            </p>
          ) : sessionsQuery.isError ? (
            <p className="px-4 py-6 text-center text-caption text-muted-foreground-2">
              {sessionsQuery.error?.message ?? "Couldn't load your sessions."}
            </p>
          ) : (
            sessions.map((s) => <SessionRow key={s.id} session={s} />)
          )}
        </SettingsCard>
      </SettingsSection>

      <Dialog open={confirmOthers} onOpenChange={setConfirmOthers}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Sign out everywhere else?</DialogTitle>
            <DialogDescription>
              {others === 1 ? "1 other session ends" : `${others} other sessions end`} now,
              including the desktop app and the CLI. You stay signed in here.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setConfirmOthers(false)}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              size="sm"
              disabled={revokeOthers.isPending}
              onClick={() =>
                revokeOthers.mutate(undefined, {
                  onSuccess: (res) => {
                    setConfirmOthers(false);
                    toast.success(
                      res.revoked === 1 ? "Signed out 1 session" : `Signed out ${res.revoked} sessions`,
                    );
                  },
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              {revokeOthers.isPending ? "Signing out…" : "Sign out"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function SessionIcon({ kind }: { kind: AuthSession["clientKind"] }): React.JSX.Element {
  const Icon = kind === "desktop" ? Laptop : kind === "cli" ? TerminalSquare : Globe;
  return <Icon className="size-4 shrink-0 text-muted-foreground-2" />;
}

function SessionRow({ session }: { session: AuthSession }): React.JSX.Element {
  const revoke = useRevokeAuthSession();
  const logout = useLogout();
  const busy = revoke.isPending || logout.isPending;

  const signOut = () => {
    if (session.current) {
      // The current session: a normal sign-out (clears this client's state and cookie).
      logout.mutate(undefined, { onError: (err) => toast.error(err.message) });
      return;
    }
    revoke.mutate(session.id, {
      onSuccess: () => toast.success(`Signed out ${sessionDeviceLabel(session)}`),
      onError: (err) => {
        // Already ended elsewhere: the refetch drops the row.
        if (err instanceof Ton618ApiError && err.status === 404) return;
        toast.error(err.message);
      },
    });
  };

  return (
    <div className="flex items-center gap-3 px-4 py-3">
      <SessionIcon kind={session.clientKind} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">
            {sessionDeviceLabel(session)}
          </span>
          {session.current && (
            <span className="shrink-0 text-micro text-muted-foreground-2">This device</span>
          )}
        </div>
        <div className="truncate text-micro text-muted-foreground-2">
          {session.current ? "Active now" : `Active ${formatRelativeTimeAgo(session.lastSeenAt)}`}
          {" · "}
          Signed in {formatRelativeTimeAgo(session.createdAt)}
        </div>
      </div>
      <Button
        type="button"
        size="xs"
        variant={session.current ? "ghost" : "destructiveGhost"}
        disabled={busy}
        onClick={signOut}
      >
        <LogOut className="size-3" />
        <span>Sign out</span>
      </Button>
    </div>
  );
}

function SessionRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="size-4 shrink-0 rounded-[3px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex items-center">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        </div>
        <div className="flex items-center">
          <LineStrut className="text-micro" />
          <Skeleton className="h-3 w-48 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-[var(--button-height-xs)] w-[78px] rounded-md" />
    </div>
  );
}
