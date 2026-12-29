import * as React from "react";
import { Globe, Laptop, TerminalSquare } from "lucide-react";
import { useSignOut } from "./use-sign-out";
import {
  Ton618ApiError,
  useAuthMe,
  useAuthSessions,
  useChangePassword,
  useRevokeAuthSession,
  useRevokeOtherAuthSessions,
  useUpdateOwnProfile,
  type AuthMe,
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
import { PictureControl } from "./picture-control";
import { SavedTextField } from "./saved-text-field";
import { sessionDeviceLabel, sortSessions } from "./sessions-model";
import { SettingsAvatar } from "./settings-identity";
import { SettingsPage } from "./settings-page";
import { signInMethods } from "./sign-in-methods-model";

/** Settings → Profile (TON-622): who you are, how you sign in, and where you are signed in (TON-118). */
export function ProfileSettings(): React.JSX.Element {
  const me = useAuthMe();
  const signedIn = Boolean(me.data?.signedIn);
  const hasPassword = signedIn && (me.data?.identities ?? []).includes("password");
  return (
    <SettingsPage title="Profile">
      <WhoYouAre me={me.data} />
      {signedIn && <SignInSection me={me.data!} hasPassword={hasPassword} />}
      {(me.isLoading || signedIn) && <SessionsSection signedIn={signedIn} />}
    </SettingsPage>
  );
}

function WhoYouAre({ me }: { me?: AuthMe }): React.JSX.Element {
  const update = useUpdateOwnProfile();
  return (
    <SettingsCard>
      <SettingsRow
        title="Picture"
        control={me ? (
          <PictureControl
            label="picture"
            busy={update.isPending}
            hasPicture={Boolean(me.avatarUrl)}
            onChange={(picture) => update.mutate({ picture }, { onError: (err) => toast.error(err.message) })}
          >
            <SettingsAvatar person={me} size={32} />
          </PictureControl>
        ) : <Skeleton className="size-8 rounded-full" />}
      />
      <SettingsRow
        title="Name"
        control={me ? (
          <SavedTextField
            aria-label="Your name"
            value={me.name ?? ""}
            placeholder={me.githubLogin}
            required
            maxLength={80}
            autoComplete="name"
            onSave={(name) => update.mutateAsync({ name })}
            className="w-40 sm:w-56"
          />
        ) : <Skeleton className="h-7 w-40 rounded-md sm:w-56" />}
      />
      {(!me || me.email) && (
        <SettingsRow
          title="Email"
          control={me ? (
            <span className="max-w-48 truncate text-label text-muted-foreground-1 sm:max-w-72" title={me.email}>{me.email}</span>
          ) : <Skeleton className="h-4 w-40" />}
        />
      )}
    </SettingsCard>
  );
}

function SignInSection({ me, hasPassword }: { me: AuthMe; hasPassword: boolean }): React.JSX.Element | null {
  const [changingPassword, setChangingPassword] = React.useState(false);
  const methods = signInMethods(me.identities ?? []);
  if (methods.length === 0) return null;
  return (
    <SettingsSection title="Sign-in">
      <SettingsCard>
        {methods.map((method) => (
          <SettingsRow
            key={method.id}
            title={method.label}
            control={method.id === "password" && hasPassword ? (
              <Button size="sm" variant="outline" onClick={() => setChangingPassword(true)}>Change password</Button>
            ) : (
              <span className="text-label text-muted-foreground-2">{method.id === "github" && me.githubLogin ? `@${me.githubLogin}` : "Connected"}</span>
            )}
          />
        ))}
      </SettingsCard>
      <ChangePasswordDialog open={changingPassword} onOpenChange={setChangingPassword} />
    </SettingsSection>
  );
}

function SessionsSection({ signedIn }: { signedIn: boolean }): React.JSX.Element {
  const sessionsQuery = useAuthSessions({ enabled: signedIn });
  const revokeOthers = useRevokeOtherAuthSessions();
  const [confirmOthers, setConfirmOthers] = React.useState(false);
  const sessions = React.useMemo(() => sortSessions(sessionsQuery.data ?? []), [sessionsQuery.data]);
  const others = sessions.filter((s) => !s.current).length;
  const loading = !signedIn || sessionsQuery.isLoading;
  const skeletons = useSkeletonCount("account-sessions", sessionsQuery.data ? sessions.length : undefined, 2, 6);

  return (
    <>
      <SettingsSection
        title="Sessions"
        action={
          <Button size="sm" variant="outline" disabled={loading || others === 0 || revokeOthers.isPending} onClick={() => setConfirmOthers(true)}>
            Sign out others
          </Button>
        }
      >
        <SettingsCard>
          {loading ? (
            Array.from({ length: skeletons }, (_, i) => <SessionRowSkeleton key={i} />)
          ) : sessionsQuery.isError ? (
            <p className="px-4 py-6 text-label text-muted-foreground-2">{sessionsQuery.error?.message ?? "Your sessions couldn’t be loaded."}</p>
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
    </>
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
  const revoke = useRevokeAuthSession();
  const logout = useSignOut();
  const busy = revoke.isPending || logout.pending;

  const signOut = () => {
    if (session.current) {
      // The current session: a normal sign-out (clears this client's state and cookie).
      logout.signOut();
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
    <div className="flex min-h-16 items-center gap-3 px-4 py-3">
      <SessionIcon kind={session.clientKind} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">
            {sessionDeviceLabel(session)}
          </span>
        </div>
        <div className="truncate text-label text-muted-foreground-2">
          {session.current ? "This device" : `Active ${formatRelativeTimeAgo(session.lastSeenAt)}`}
        </div>
      </div>
      <Button
        type="button"
        size="sm"
        variant="ghost"
        className="-mr-1.5"
        disabled={busy}
        onClick={signOut}
      >
        Sign out
      </Button>
    </div>
  );
}

function SessionRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex min-h-16 items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="size-4 shrink-0 rounded-[3px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex items-center">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        </div>
        <div className="flex items-center">
          <LineStrut className="text-label" />
          <Skeleton className="h-3 w-24 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-7 w-16 rounded-md" />
    </div>
  );
}
