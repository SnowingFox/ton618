import * as React from "react";
import { Check, Copy, ExternalLink, Globe, KeyRound, Trash2 } from "lucide-react";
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
import { DotGridLoader, Input, ProviderLogo, Skeleton, cn, toast } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { ConnectionStatusPill } from "./add-connection-sheet";

/*
 * Web sign-in for subscriptions (Settings → Models → Connect Codex / Claude). The connection is
 * user-level and stored encrypted on the server; every thread, bot and subagent of the user runs
 * on it, on any device. Codex signs in with OpenAI's device code; Claude takes the token
 * `claude setup-token` prints (Anthropic has no web OAuth for third-party apps).
 */

const PRIMARY_BUTTON =
  "inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-3.5 text-[13px] font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-50";
const SECONDARY_BUTTON =
  "inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3.5 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50";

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
  className,
}: {
  provider?: ModelConnectionProvider;
  className?: string;
}): React.JSX.Element | null {
  const query = useModelConnections();
  const remove = useDeleteModelConnection();
  const rows = (query.data ?? []).filter((c) => !provider || c.provider === provider);
  if (query.isLoading) {
    return (
      <div className={cn("flex items-center gap-3 py-2", className)}>
        <Skeleton className="size-8 rounded-xl" />
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-3.5 w-28" />
          <Skeleton className="h-3 w-40" />
        </div>
      </div>
    );
  }
  if (rows.length === 0) return null;
  return (
    <div className={cn("flex flex-col", className)}>
      {rows.map((c) => (
        <WebConnectionRow
          key={c.id}
          connection={c}
          removing={remove.isPending && remove.variables === c.id}
          onRemove={() =>
            remove.mutate(c.id, {
              onSuccess: () => toast.success(`Removed ${c.label}`),
              onError: (err) => toast.error(err.message),
            })
          }
        />
      ))}
    </div>
  );
}

function WebConnectionRow({
  connection,
  removing,
  onRemove,
}: {
  connection: ModelConnection;
  removing: boolean;
  onRemove: () => void;
}): React.JSX.Element {
  const detail = [
    connection.accountLabel,
    connection.planType ? `${connection.planType} plan` : "",
    `Signed in on the web ${formatRelativeTimeAgo(connection.createdAt)}`,
  ]
    .filter(Boolean)
    .join(" · ");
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
            tone={connection.status === "connected" ? "connected" : "disconnected"}
            label={connection.status === "connected" ? "Connected" : "Reconnect needed"}
          />
        </span>
        <span className="truncate text-[12.5px] text-muted-foreground-2">
          {connection.status === "needs_reconnect" && connection.lastError
            ? connection.lastError
            : detail}
        </span>
      </div>
      <button
        type="button"
        disabled={removing}
        onClick={onRemove}
        className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12.5px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
      >
        {removing ? <DotGridLoader size={11} /> : <Trash2 className="size-3.5" />}
        <span>Remove</span>
      </button>
    </div>
  );
}

function SectionHeading({
  icon,
  title,
  badge,
}: {
  icon: React.ReactNode;
  title: string;
  badge?: string;
}): React.JSX.Element {
  return (
    <div className="flex items-center gap-2 text-[13.5px] font-medium text-foreground">
      {icon}
      <span>{title}</span>
      {badge && (
        <span className="rounded-full bg-secondary px-1.5 py-px text-[10.5px] font-medium text-muted-foreground-1">
          {badge}
        </span>
      )}
    </div>
  );
}

/** Codex: OpenAI device-code sign-in (no CLI needed). */
export function CodexWebSignIn(): React.JSX.Element {
  const start = useStartCodexDevice();
  const cancel = useCancelCodexDevice();
  const [sessionId, setSessionId] = React.useState<string | undefined>(undefined);
  const sessionQuery = useCodexDeviceSession(sessionId);
  const session = sessionQuery.data ?? start.data;
  const [copied, setCopied] = React.useState(false);
  const status = sessionId ? session?.status : undefined;

  React.useEffect(() => {
    if (status === "connected") toast.success("Codex subscription connected");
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
    setCopied(false);
    start.mutate(undefined, {
      onSuccess: (s) => setSessionId(s.sessionId),
      onError: (err) => toast.error(err.message),
    });
  };

  const copyCode = async () => {
    if (!session?.userCode) return;
    try {
      await navigator.clipboard.writeText(session.userCode);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      toast.error("Couldn't copy the code");
    }
  };

  const pending = status === "pending";
  const failed = status === "expired" || status === "denied" || status === "error";

  return (
    <div className="flex flex-col gap-3">
      <SectionHeading
        icon={<Globe className="size-3.5 text-muted-foreground-2" />}
        title="Sign in with ChatGPT"
        badge="Recommended"
      />
      <p className="text-[13px] leading-relaxed text-muted-foreground-2">
        Authorize on OpenAI with a one-time device code. No CLI needed: the sign-in is saved to
        your account (encrypted) and every thread, bot and subagent uses it, on any device.
      </p>

      {pending && session ? (
        <div className="flex flex-col gap-3 rounded-xl bg-secondary/45 px-4 py-3.5">
          <span className="text-[12.5px] text-muted-foreground-2">
            1. Copy this code. 2. Open the verification page, sign in to ChatGPT and enter it.
          </span>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 truncate font-mono text-[22px] font-semibold tracking-[0.18em] text-foreground tabular-nums">
              {session.userCode}
            </code>
            <button
              type="button"
              aria-label="Copy code"
              onClick={() => void copyCode()}
              className="flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              {copied ? (
                <Check className="size-4 text-emerald-600 dark:text-emerald-400" />
              ) : (
                <Copy className="size-4" />
              )}
            </button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <a
              href={session.verificationUrl}
              target="_blank"
              rel="noreferrer noopener"
              className={PRIMARY_BUTTON}
            >
              <ExternalLink className="size-3.5" />
              <span>Open verification page</span>
            </a>
            <button
              type="button"
              onClick={() => {
                if (sessionId) cancel.mutate(sessionId);
                setSessionId(undefined);
                start.reset();
              }}
              className={SECONDARY_BUTTON}
            >
              Cancel
            </button>
            <span className="ml-auto flex items-center gap-1.5 text-[12.5px] text-muted-foreground-2">
              <DotGridLoader size={11} />
              <span className="text-shimmer">Waiting for approval…</span>
            </span>
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" disabled={start.isPending} onClick={begin} className={PRIMARY_BUTTON}>
            {start.isPending && <DotGridLoader size={11} />}
            <span>
              {status === "connected"
                ? "Add another account"
                : start.isPending
                  ? "Starting…"
                  : failed
                    ? "Try again"
                    : "Get a device code"}
            </span>
          </button>
          {status === "connected" && (
            <span className="text-[12.5px] text-emerald-700 dark:text-emerald-400">
              Connected. New turns run on this subscription.
            </span>
          )}
          {failed && (
            <span className="text-[12.5px] text-destructive">
              {session?.message ||
                (status === "expired"
                  ? "The code expired. Get a new one."
                  : status === "denied"
                    ? "The sign-in was declined on OpenAI."
                    : "The sign-in failed.")}
            </span>
          )}
        </div>
      )}

      <p className="text-[12px] leading-relaxed text-muted-foreground-3">
        Personal ChatGPT accounts: turn on <span className="text-muted-foreground-1">Enable device
        code authorization for Codex</span> in ChatGPT Settings → Security first. Workspace accounts:
        your workspace owner allows device-code sign-in under Workspace settings → Permissions &
        roles → Codex Local.
      </p>

      <WebConnectionList provider="codex" />
    </div>
  );
}

/** Claude: paste the long-lived token `claude setup-token` prints. */
export function ClaudeWebSignIn(): React.JSX.Element {
  const connect = useConnectClaude();
  const [token, setToken] = React.useState("");
  const [copied, setCopied] = React.useState(false);
  const trimmed = token.trim();
  const looksValid = trimmed.startsWith("sk-ant-");

  const save = () => {
    connect.mutate(
      { token: trimmed },
      {
        onSuccess: () => {
          setToken("");
          toast.success("Claude subscription connected");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const copyCmd = async () => {
    try {
      await navigator.clipboard.writeText("claude setup-token");
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      toast.error("Couldn't copy the command");
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <SectionHeading
        icon={<KeyRound className="size-3.5 text-muted-foreground-2" />}
        title="Paste a setup token"
        badge="Recommended"
      />
      <p className="text-[13px] leading-relaxed text-muted-foreground-2">
        Anthropic doesn't offer a web sign-in for Claude subscriptions in third-party apps. Run
        this once on any computer with the Claude CLI, sign in with your Pro or Max plan, and paste
        the token it prints. The token is stored encrypted on your account and every thread, bot
        and subagent uses it, on any device.
      </p>
      <div className="flex items-center justify-between gap-2 rounded-xl bg-secondary/55 px-3.5 py-2.5">
        <div className="flex min-w-0 items-center gap-2 font-mono text-[12.5px]">
          <span aria-hidden="true" className="select-none text-muted-foreground-3">
            $
          </span>
          <code className="truncate text-foreground">claude setup-token</code>
        </div>
        <button
          type="button"
          aria-label="Copy command"
          onClick={() => void copyCmd()}
          className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          {copied ? (
            <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
          ) : (
            <Copy className="size-3.5" />
          )}
        </button>
      </div>
      <div className="flex items-center gap-2">
        <Input
          type="password"
          autoComplete="off"
          spellCheck={false}
          placeholder="sk-ant-oat01-…"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && looksValid && !connect.isPending) save();
          }}
          className="h-8 flex-1 font-mono text-[12.5px]"
        />
        <button
          type="button"
          disabled={!looksValid || connect.isPending}
          onClick={save}
          className={PRIMARY_BUTTON}
        >
          {connect.isPending && <DotGridLoader size={11} />}
          <span>{connect.isPending ? "Saving…" : "Connect"}</span>
        </button>
      </div>
      {trimmed && !looksValid && (
        <p className="text-[12px] text-muted-foreground-2">
          A setup token starts with <code className="font-mono">sk-ant-</code>.
        </p>
      )}
      <WebConnectionList provider="claude" />
    </div>
  );
}
