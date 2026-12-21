import * as React from "react";
import { Globe, Laptop, LogOut, TerminalSquare } from "lucide-react";
import { useNavigate } from "react-router-dom";
import {
  Ton618ApiError,
  useAuthMe,
  useAuthSessions,
  useChangePassword,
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
  Input,
  Label,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { LineStrut } from "../machines/machine-status";
import { useSkeletonCount } from "../machines/use-live-ui";
import { SettingsAvatar } from "./settings-identity";
import { sessionDeviceLabel, sortSessions } from "./sessions-model";

/**
 * Settings → Account: where you are signed in (browsers, the desktop app, `ton login`), with
 * Sign out per session and Sign out everywhere else (TON-118).
 */
export function AccountSettings(): React.JSX.Element {
  const me = useAuthMe();
  const signedIn = Boolean(me.data?.signedIn);
  const name = me.data?.name || me.data?.githubLogin || me.data?.email;
  const sessionsQuery = useAuthSessions({ enabled: signedIn });
  const revokeOthers = useRevokeOtherAuthSessions();
  const [confirmOthers, setConfirmOthers] = React.useState(false);

  const sessions = React.useMemo(() => sortSessions(sessionsQuery.data ?? []), [sessionsQuery.data]);
  const others = sessions.filter((s) => !s.current).length;
  const loading = me.isLoading || (signedIn && sessionsQuery.isLoading);
  const skeletons = useSkeletonCount("account-sessions", sessionsQuery.data ? sessions.length : undefined, 2, 6);
  const hasPassword = signedIn && (me.data?.identities ?? []).includes("password");
  const [changingPassword, setChangingPassword] = React.useState(false);

  return (
    <div className="flex flex-col gap-6">
      {signedIn && name && (
        <SettingsSection title="Account profile">
          <SettingsCard>
            <div className="flex items-center gap-3 p-4">
              <SettingsAvatar person={me.data} size={40} />
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="truncate text-[14px] font-medium tracking-[-0.01em]">{name}</span>
                {me.data?.email && me.data.email !== name && (
                  <span className="truncate text-caption text-muted-foreground-2">{me.data.email}</span>
                )}
              </div>
            </div>
          </SettingsCard>
        </SettingsSection>
      )}

      <SettingsSection
        title="Sessions"
        count={!loading && signedIn && sessions.length > 0 ? sessions.length : undefined}
        action={
          signedIn ? (
            <Button
              size="sm"
              variant="plate"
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

      {hasPassword && (
        <SettingsSection title="Security">
          <SettingsCard>
            <SettingsRow
              title="Password"
              description="You sign in with a username and password."
              control={
                <Button size="sm" variant="plate" onClick={() => setChangingPassword(true)}>
                  Change password
                </Button>
              }
            />
          </SettingsCard>
        </SettingsSection>
      )}
      <ChangePasswordDialog open={changingPassword} onOpenChange={setChangingPassword} />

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

/** Current + new password; a successful change ends the user's other sessions (TON-189). */
function ChangePasswordDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const change = useChangePassword();
  const [current, setCurrent] = React.useState("");
  const [next, setNext] = React.useState("");
  const [error, setError] = React.useState<string | null>(null);
  const close = (o: boolean) => {
    if (!o) {
      setCurrent("");
      setNext("");
      setError(null);
    }
    onOpenChange(o);
  };
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    change.mutate(
      { currentPassword: current, newPassword: next },
      {
        onSuccess: (res) => {
          close(false);
          toast.success(
            res.revokedSessions > 0 ? "Password changed. Other sessions were signed out" : "Password changed",
          );
        },
        onError: (err) => setError(err.message),
      },
    );
  };
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Change password</DialogTitle>
            <DialogDescription>At least 10 characters. Your other sessions are signed out.</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pw-current" className="text-caption text-muted-foreground-1">
              Current password
            </Label>
            <Input
              id="pw-current"
              type="password"
              autoComplete="current-password"
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
              required
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pw-new" className="text-caption text-muted-foreground-1">
              New password
            </Label>
            <Input
              id="pw-new"
              type="password"
              autoComplete="new-password"
              minLength={10}
              value={next}
              onChange={(e) => setNext(e.target.value)}
              required
            />
          </div>
          <p
            role="alert"
            className={`min-h-[1lh] text-micro text-destructive ${error ? "" : "opacity-0 select-none"}`}
          >
            {error || " "}
          </p>
          <DialogFooter>
            <Button type="button" variant="outline" size="sm" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="plate" size="sm" disabled={change.isPending || !current || next.length < 10}>
              {change.isPending ? "Saving…" : "Change password"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function SessionIcon({ kind }: { kind: AuthSession["clientKind"] }): React.JSX.Element {
  const Icon = kind === "desktop" ? Laptop : kind === "cli" ? TerminalSquare : Globe;
  return <Icon className="size-4 shrink-0 text-muted-foreground-2" />;
}

function SessionRow({ session }: { session: AuthSession }): React.JSX.Element {
  const navigate = useNavigate();
  const revoke = useRevokeAuthSession();
  const logout = useLogout();
  const busy = revoke.isPending || logout.isPending;

  const signOut = () => {
    if (session.current) {
      // The current session: a normal sign-out (clears this client's state and cookie).
      logout.mutate(undefined, {
        onSuccess: () => navigate("/signin", { replace: true }),
        onError: (err) => toast.error(err.message),
      });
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
        variant="ghost"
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
