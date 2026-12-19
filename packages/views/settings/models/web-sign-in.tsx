import * as React from "react";
import { Check, Copy, ExternalLink, Unplug } from "lucide-react";
import {
  useCancelCodexDevice,
  useCodexDeviceSession,
  useConnectClaude,
  useDeleteModelConnection,
  useModelConnections,
  useStartCodexDevice,
  type ModelConnection,
  type ModelConnectionProvider,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  IconButton,
  Input,
  ProviderLogo,
  Skeleton,
  cn,
  copyText,
  toast,
  buttonVariants,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { ConnectionStatusPill } from "./add-connection-sheet";
import { codexPrerequisiteHint, type CodexPrerequisiteHint } from "./codex-device-hint";

/*
 * Web sign-in for subscriptions (Settings → Models → Connect Codex / Claude). The connection is
 * user-level and stored encrypted on the server; every thread, bot and subagent of the user runs
 * on it, on any device. Codex signs in with OpenAI's device code; Claude takes the token
 * `claude setup-token` prints (Anthropic has no web OAuth for third-party apps).
 */

/**
 * Sign-in sheet buttons (TON-171, owner: no black fills). The main step is a hairline outline
 * button, the secondary step a soft fill, and the quiet one a ghost; all at the 32px sheet size.
 */
export const PRIMARY_BUTTON = cn(buttonVariants({ variant: "outline" }), "h-9 px-4");
export const SECONDARY_BUTTON = buttonVariants({ variant: "soft" });
export const QUIET_BUTTON = buttonVariants({ variant: "ghost" });

export const MODEL_CONNECTION_LABELS: Record<ModelConnectionProvider, string> = {
  codex: "Codex (ChatGPT)",
  claude: "Claude",
};

function connectionLogo(provider: ModelConnectionProvider): string {
  return provider === "codex" ? "codex" : "claude-code";
}

/** Web-connected subscriptions of one provider (or all when `provider` is omitted). */
export function WebConnectionList({
  provider,
  compact = false,
  className,
}: {
  provider?: ModelConnectionProvider;
  /** Account and plan only (the connect sheet); the full list adds when it was signed in. */
  compact?: boolean;
  className?: string;
}): React.JSX.Element | null {
  const query = useModelConnections();
  const remove = useDeleteModelConnection();
  const rows = (query.data ?? []).filter((c) => !provider || c.provider === provider);
  if (query.isLoading) {
    return <WebConnectionRowSkeleton className={className} />;
  }
  if (rows.length === 0) return null;
  return (
    <div className={cn("flex flex-col", className)}>
      {rows.map((c) => (
        <WebConnectionRow
          key={c.id}
          connection={c}
          compact={compact}
          removing={remove.isPending && remove.variables === c.id}
          onRemove={() =>
            remove.mutate(c.id, {
              onSuccess: () => toast.success(`Disconnected ${c.label}`),
              onError: (err) => toast.error(err.message),
            })
          }
        />
      ))}
    </div>
  );
}

function WebConnectionRowSkeleton({ className }: { className?: string }): React.JSX.Element {
  return (
    <div className={cn("flex items-center gap-3 py-2.5", className)}>
      <Skeleton className="size-8 rounded-xl" />
      <div className="flex flex-1 flex-col gap-1.5">
        <Skeleton className="h-3.5 w-28" />
        <Skeleton className="h-3 w-40" />
      </div>
    </div>
  );
}

function WebConnectionRow({
  connection,
  compact,
  removing,
  onRemove,
}: {
  connection: ModelConnection;
  compact: boolean;
  removing: boolean;
  onRemove: () => void;
}): React.JSX.Element {
  const detail = [
    connection.accountLabel,
    connection.planType ? `${connection.planType} plan` : "",
    compact ? "" : `Signed in on the web ${formatRelativeTimeAgo(connection.createdAt)}`,
  ]
    .filter(Boolean)
    .join(" · ");
  const needsReconnect = connection.status === "needs_reconnect";
  return (
    <div className="flex items-center gap-3 py-2.5">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-secondary/65 text-foreground">
        <ProviderLogo provider={connectionLogo(connection.provider)} size={16} mono />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2">
          <span className="truncate text-[13.5px] font-medium text-foreground">
            {connection.label || MODEL_CONNECTION_LABELS[connection.provider]}
          </span>
          <ConnectionStatusPill
            tone={needsReconnect ? "muted" : "connected"}
            label={needsReconnect ? "Signed out" : "Connected"}
          />
        </span>
        {(needsReconnect && connection.lastError) || detail ? (
          <span className="truncate text-[12.5px] text-muted-foreground-2">
            {needsReconnect && connection.lastError ? connection.lastError : detail}
          </span>
        ) : null}
      </div>
      <Button
        type="button"
        disabled={removing}
        onClick={onRemove}
        className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12.5px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
      >
        {removing ? <DotGridLoader size={11} /> : <Unplug className="size-3.5" />}
        <span>Disconnect</span>
      </Button>
    </div>
  );
}

/** Copy button with a short check-mark confirmation. */
function CopyButton({
  text,
  label,
  className,
  iconClassName = "size-4",
}: {
  text: string;
  label: string;
  className?: string;
  iconClassName?: string;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  const resetTimer = React.useRef<number | undefined>(undefined);
  React.useEffect(() => () => window.clearTimeout(resetTimer.current), []);
  return (
    <IconButton
      type="button"
      label={label}
      size="icon-sm"
      onClick={async () => {
        if (await copyText(text)) {
          setCopied(true);
          window.clearTimeout(resetTimer.current);
          resetTimer.current = window.setTimeout(() => setCopied(false), 1500);
        } else {
          toast.error("Couldn't copy");
        }
      }}
      className={cn(
        "flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground",
        className,
      )}
    >
      {copied ? (
        <Check className={cn(iconClassName, "text-emerald-600 dark:text-emerald-400")} />
      ) : (
        <Copy className={iconClassName} />
      )}
    </IconButton>
  );
}

/** How many web connections a provider has, and whether the list is still loading. */
function useProviderConnections(provider: ModelConnectionProvider) {
  const query = useModelConnections();
  return {
    loading: query.isLoading,
    count: (query.data ?? []).filter((c) => c.provider === provider).length,
  };
}

function SignInSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-3">
      <Skeleton className="h-3.5 w-64" />
      <Skeleton className="h-9 w-44 rounded-lg" />
    </div>
  );
}

/** The one inline hint for a disabled device-code setting; never shown otherwise. */
export function CodexPrerequisiteNote({
  hint,
}: {
  hint: CodexPrerequisiteHint;
}): React.JSX.Element {
  return (
    <p className="text-[12.5px] leading-relaxed text-muted-foreground-1">
      {hint === "workspace" ? (
        <>Ask your workspace owner to allow device-code sign-in for Codex, then try again.</>
      ) : (
        <>
          Turn on <span className="font-medium text-foreground">device code authorization for Codex</span>{" "}
          in{" "}
          <a
            href="https://chatgpt.com/#settings/Security"
            target="_blank"
            rel="noreferrer noopener"
            className="underline decoration-border-2 underline-offset-2 transition-colors hover:text-foreground"
          >
            ChatGPT Settings → Security
          </a>
          , then try again.
        </>
      )}
    </p>
  );
}

/**
 * Codex: OpenAI device-code sign-in (no CLI needed). Idle: one "Sign in with ChatGPT" button.
 * Pending: the code, "Open verification page" and a waiting indicator. Connected: compact rows.
 */
export function CodexWebSignIn({
  hasOtherConnection = false,
  onPendingChange,
}: {
  /** A paired-device CLI session already connects Codex: offer sign-in as a quiet action. */
  hasOtherConnection?: boolean;
  /** Told when a device code goes on screen and off it (the sheet hides everything else). */
  onPendingChange?: (pending: boolean) => void;
}): React.JSX.Element {
  const start = useStartCodexDevice();
  const cancel = useCancelCodexDevice();
  const connections = useProviderConnections("codex");
  const [sessionId, setSessionId] = React.useState<string | undefined>(undefined);
  const sessionQuery = useCodexDeviceSession(sessionId);
  const session = sessionQuery.data ?? start.data;
  const status = sessionId ? session?.status : undefined;

  React.useEffect(() => {
    if (status === "connected") toast.success("Codex connected");
  }, [status]);

  // Stop polling a pending session when the sheet closes.
  const sessionRef = React.useRef<string | undefined>(undefined);
  sessionRef.current = status === "pending" ? sessionId : undefined;
  React.useEffect(
    () => () => {
      if (sessionRef.current) cancel.mutate(sessionRef.current);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const begin = () => {
    // Drop a settled session so its error doesn't linger while the new code is requested.
    setSessionId(undefined);
    start.mutate(undefined, {
      onSuccess: (s) => setSessionId(s.sessionId),
    });
  };

  const stop = () => {
    if (sessionId) cancel.mutate(sessionId);
    setSessionId(undefined);
    start.reset();
  };

  const pending = status === "pending";
  const showingCode = pending && Boolean(session);
  React.useEffect(() => {
    onPendingChange?.(showingCode);
  }, [showingCode, onPendingChange]);
  const failed = status === "expired" || status === "denied" || status === "error";
  const startError = start.error?.message;
  const errorText = failed
    ? session?.message ||
      (status === "expired"
        ? "The code expired."
        : status === "denied"
          ? "OpenAI declined the sign-in."
          : "The sign-in failed.")
    : startError;
  const hint = codexPrerequisiteHint({
    status: failed ? status : undefined,
    message: failed ? session?.message : undefined,
    error: startError,
  });

  if (connections.loading) return <SignInSkeleton />;
  const connected = connections.count > 0 || hasOtherConnection;

  if (pending && session) {
    return (
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-2 rounded-xl bg-secondary/45 py-3 pr-2 pl-4">
          <code className="min-w-0 flex-1 truncate font-mono text-[26px] font-semibold tracking-[0.18em] text-foreground tabular-nums">
            {session.userCode}
          </code>
          <CopyButton text={session.userCode} label="Copy code" />
        </div>
        <a
          href={session.verificationUrl}
          target="_blank"
          rel="noreferrer noopener"
          className={cn(PRIMARY_BUTTON, "w-full")}
        >
          <ExternalLink className="size-3.5" />
          <span>Open verification page</span>
        </a>
        <div className="flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-[12.5px] text-muted-foreground-2">
            <DotGridLoader size={11} />
            <span className="ton-shimmer">Waiting for approval</span>
          </span>
          <Button type="button" variant="ghost" size="xs" onClick={stop} className={cn(QUIET_BUTTON, "-mr-3 h-7")}>
            Cancel
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <WebConnectionList provider="codex" compact />
      {errorText ? (
        <div className="flex flex-col gap-1">
          <p role="alert" className="text-[12.5px] text-destructive">
            {errorText}
          </p>
          {hint && <CodexPrerequisiteNote hint={hint} />}
        </div>
      ) : null}
      {connected && !errorText ? (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          disabled={start.isPending}
          onClick={begin}
          className={cn(QUIET_BUTTON, "-ml-3 w-fit")}
        >
          {start.isPending && <DotGridLoader size={11} />}
          <span>
            {start.isPending
              ? "Starting…"
              : connections.count > 0
                ? "Sign in another ChatGPT account"
                : "Sign in with ChatGPT"}
          </span>
        </Button>
      ) : (
        <>
          {!connected && !errorText && (
            <p className="text-[13px] text-muted-foreground-2">
              Use your ChatGPT plan in every thread, on any device.
            </p>
          )}
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={start.isPending}
            onClick={begin}
            className={cn(PRIMARY_BUTTON, "w-fit")}
          >
            {start.isPending && <DotGridLoader size={11} />}
            <span>
              {start.isPending ? "Starting…" : errorText ? "Try again" : "Sign in with ChatGPT"}
            </span>
          </Button>
        </>
      )}
    </div>
  );
}

/** Claude: paste the long-lived token `claude setup-token` prints. */
export function ClaudeWebSignIn({
  hasOtherConnection = false,
}: {
  /** A paired-device CLI session already connects Claude: offer the paste as a quiet action. */
  hasOtherConnection?: boolean;
}): React.JSX.Element {
  const connect = useConnectClaude();
  const connections = useProviderConnections("claude");
  const [editing, setEditing] = React.useState(false);
  const [token, setToken] = React.useState("");
  const trimmed = token.trim();
  const looksValid = trimmed.startsWith("sk-ant-");

  const save = () => {
    connect.mutate(
      { token: trimmed },
      {
        onSuccess: () => {
          setToken("");
          setEditing(false);
          toast.success("Claude connected");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  if (connections.loading) return <SignInSkeleton />;
  const connected = connections.count > 0 || hasOtherConnection;

  if (editing) {
    return (
      <div className="flex flex-col gap-2">
        <form
          className="flex items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (looksValid && !connect.isPending) save();
          }}
        >
          <Input
            type="password"
            autoFocus
            autoComplete="off"
            spellCheck={false}
            aria-label="Claude setup token"
            placeholder="sk-ant-oat01-…"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            className="h-9 flex-1 rounded-lg font-mono text-[12.5px]"
          />
          <Button
            type="submit"
            variant="outline"
            size="sm"
            disabled={!looksValid || connect.isPending}
            className={PRIMARY_BUTTON}
          >
            {connect.isPending && <DotGridLoader size={11} />}
            <span>{connect.isPending ? "Saving…" : "Save"}</span>
          </Button>
        </form>
        <div className="flex items-center justify-between gap-2">
          {trimmed && !looksValid ? (
            <p className="text-[12.5px] text-destructive">
              Tokens start with <code className="font-mono">sk-ant-</code>.
            </p>
          ) : (
            <p className="flex min-w-0 items-center gap-1 text-[12.5px] text-muted-foreground-2">
              <span>Run</span>
              <code className="rounded bg-secondary/75 px-1 py-px font-mono text-[12px] text-foreground">
                claude setup-token
              </code>
              <CopyButton
                text="claude setup-token"
                label="Copy command"
                className="size-6 rounded-md"
                iconClassName="size-3"
              />
              <span>and paste the result.</span>
            </p>
          )}
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => {
              setEditing(false);
              setToken("");
            }}
            className={cn(QUIET_BUTTON, "-mr-3 h-7 shrink-0")}
          >
            Cancel
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <WebConnectionList provider="claude" compact />
      {connected ? (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          onClick={() => setEditing(true)}
          className={cn(QUIET_BUTTON, "-ml-3 w-fit")}
        >
          {connections.count > 0 ? "Paste another token" : "Paste token"}
        </Button>
      ) : (
        <>
          <p className="text-[13px] text-muted-foreground-2">
            Use your Pro or Max plan in every thread, on any device.
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setEditing(true)}
            className={cn(PRIMARY_BUTTON, "w-fit")}
          >
            Paste token
          </Button>
        </>
      )}
    </div>
  );
}
