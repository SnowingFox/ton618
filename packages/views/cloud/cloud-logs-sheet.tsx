import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Skeleton,
  cn,
  Notice,
  NoticeAction,
} from "@ton618/ui";
import { cloudServiceLabel, formatClock, shortSandboxId } from "./cloud-model";
import { useSandboxLogs } from "./cloud-sandbox-detail";
import { CopyableId } from "./cloud-state";

const LEVELS = [
  { id: "", label: "All" },
  { id: "info", label: "Info" },
  { id: "warn", label: "Warnings" },
  { id: "error", label: "Errors" },
] as const;

/**
 * The provider's logs for one sandbox (TON-204): a sheet over the detail pane with level chips
 * and a mono log body that follows the tail while the sandbox runs. The request id sits in the
 * header so a screenshot of the logs is enough to report a problem.
 */
export function CloudLogsSheet({
  sandbox,
  open,
  onOpenChange,
}: {
  sandbox: CloudSandbox;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        forceBackdrop
        data-slot="cloud-logs-sheet"
        className="flat-overlay flex h-[min(620px,calc(100dvh-4rem))] flex-col gap-0 overflow-hidden p-0 sm:max-w-[760px]"
      >
        {open && <LogsBody sandbox={sandbox} />}
      </DialogContent>
    </Dialog>
  );
}

function LogsBody({ sandbox }: { sandbox: CloudSandbox }): React.JSX.Element {
  const [level, setLevel] = React.useState("");
  const live = sandbox.state === "running";
  const query = useSandboxLogs(sandbox.id, level, true, live);
  const lines = query.data?.lines ?? [];
  const ref = React.useRef<HTMLDivElement>(null);

  // Follow the tail while running, unless the reader scrolled up.
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 48) el.scrollTop = el.scrollHeight;
  }, [lines.length]);

  return (
    <>
      <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b-[0.5px] border-border-1 py-2 pr-12 pl-4">
        <DialogTitle className="text-label font-medium text-foreground">Logs</DialogTitle>
        <DialogDescription className="flex min-w-0 items-center gap-2 text-caption text-muted-foreground-2">
          <span className="font-mono tabular-nums">{shortSandboxId(sandbox.id)}</span>
          <span aria-hidden className="text-muted-foreground-3">·</span>
          <span className="truncate">{cloudServiceLabel(sandbox)}</span>
          {sandbox.requestId && (
            <>
              <span aria-hidden className="text-muted-foreground-3">·</span>
              <CopyableId value={sandbox.requestId} label="Request ID" iconAlways />
            </>
          )}
        </DialogDescription>
      </div>
      <div className="flex shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-3 py-1.5">
        {LEVELS.map((l) => (
          <button
            key={l.id || "all"}
            type="button"
            aria-pressed={level === l.id}
            onClick={() => setLevel(l.id)}
            className={cn(
              "inline-flex h-6 cursor-pointer items-center rounded-[4px] px-2 text-caption outline-none transition-colors duration-100 focus-visible:ring-2 focus-visible:ring-ring/25",
              level === l.id
                ? "bg-secondary font-medium text-foreground"
                : "text-muted-foreground-2 hover:bg-secondary/60 hover:text-foreground",
            )}
          >
            {l.label}
          </button>
        ))}
      </div>
      <div
        ref={ref}
        data-slot="cloud-log-body"
        className="min-h-0 flex-1 overflow-auto bg-section/40 px-4 py-2 font-mono text-[11.5px] leading-[18px]"
        style={{ fontFamily: "var(--font-terminal)" }}
      >
        {query.isLoading ? (
          <div className="flex flex-col gap-1.5 py-1">
            {Array.from({ length: 10 }, (_, i) => (
              <Skeleton key={i} className="h-3 rounded-[3px]" style={{ width: `${40 + ((i * 37) % 55)}%` }} />
            ))}
          </div>
        ) : query.isError ? (
          <Notice form="block" className="py-6 font-sans" details={query.error ? [{ label: "Message", value: query.error.message }] : []} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
            The logs couldn't load.
          </Notice>
        ) : lines.length === 0 ? (
          <p className="py-6 text-center font-sans text-caption text-muted-foreground-2">
            {live ? "Waiting for output…" : "No log lines."}
          </p>
        ) : (
          lines.map((line, i) => (
            <div key={`${line.at}-${i}`} className="grid grid-cols-[72px_44px_minmax(0,1fr)] gap-x-2">
              <span className="text-muted-foreground-3 tabular-nums">{formatClock(line.at)}</span>
              <span
                className={cn(
                  "uppercase",
                  line.level === "error"
                    ? "text-destructive/80"
                    : line.level === "warn"
                      ? "text-warning-fg"
                      : "text-muted-foreground-3",
                )}
              >
                {line.level ? line.level.slice(0, 4) : ""}
              </span>
              <span className="break-words whitespace-pre-wrap text-muted-foreground-1">{line.message}</span>
            </div>
          ))
        )}
      </div>
    </>
  );
}
