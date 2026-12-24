import * as React from "react";
import { Unplug } from "lucide-react";
import {
  useDeleteModelConnection,
  useModelConnections,
  type ModelConnection,
  type ModelConnectionProvider,
} from "@ton618/core";
import {
  Pressable, DotGridLoader, ProviderLogo, Skeleton, cn, toast, buttonVariants,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { ConnectionStatusPill } from "./connection-status-pill";

// Existing web sign-ins stay visible and removable. New subscriptions use the computer sign-in step.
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
      <Pressable
        type="button"
        disabled={removing}
        onClick={onRemove}
        className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12.5px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
      >
        {removing ? <DotGridLoader size={11} /> : <Unplug className="size-3.5" />}
        <span>Disconnect</span>
      </Pressable>
    </div>
  );
}
