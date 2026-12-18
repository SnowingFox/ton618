import * as React from "react";
import { Check, Copy } from "lucide-react";
import type { CloudSandbox } from "@ton618/core";
import { DotGridLoader, cn, copyText, toast } from "@ton618/ui";
import { cloudStateMeta, type CloudStateMeta } from "./cloud-model";

/**
 * Small shared Cloud pieces: the state mark (pixel loader while live, a muted dot otherwise) and
 * the copyable mono id (request id, sandbox id) the owner quotes when debugging.
 */

/** The state's mark: DotGridLoader while starting or working, else a muted 6px dot. */
export function CloudStateMark({
  meta,
  size = 10,
  className,
}: {
  meta: CloudStateMeta;
  size?: number;
  className?: string;
}): React.JSX.Element {
  if (meta.live) {
    return (
      <DotGridLoader
        size={size}
        label={meta.label}
        className={cn("shrink-0 text-muted-foreground-1", className)}
      />
    );
  }
  return (
    <span
      aria-hidden="true"
      data-tone={meta.tone}
      className={cn("inline-block size-1.5 shrink-0 rounded-full", meta.dotClass, className)}
    />
  );
}

/** Mark + label ("● Running"), the list's state cell and the detail's first chip. */
export function CloudStateLabel({
  sandbox,
  className,
}: {
  sandbox: Pick<CloudSandbox, "display" | "busy" | "unavailable"> & { state?: CloudSandbox["state"] };
  className?: string;
}): React.JSX.Element {
  const meta = cloudStateMeta(sandbox);
  return (
    <span
      data-slot="cloud-state"
      data-state={meta.tone}
      className={cn("inline-flex min-w-0 items-center gap-1.5", className)}
    >
      <span className="inline-flex size-3 shrink-0 items-center justify-center">
        <CloudStateMark meta={meta} />
      </span>
      <span className={cn("truncate", meta.tone === "ended" ? "text-muted-foreground-1" : "text-foreground")}>
        {meta.label}
      </span>
    </span>
  );
}

/**
 * A copyable mono id ("req_7f3a9c…"): muted, tabular, copy on click with a quiet check. Stops
 * propagation so it can sit inside a clickable row.
 */
export function CopyableId({
  value,
  label = "ID",
  display,
  className,
  iconAlways = false,
}: {
  value: string;
  /** What the toast and aria say ("Request ID"). */
  label?: string;
  /** Shown text when it should differ from the value (a shortened id). */
  display?: string;
  className?: string;
  /** Keep the copy icon visible (not only on hover). */
  iconAlways?: boolean;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  React.useEffect(() => {
    if (!copied) return;
    const id = window.setTimeout(() => setCopied(false), 1200);
    return () => window.clearTimeout(id);
  }, [copied]);
  return (
    <button
      type="button"
      data-slot="cloud-copy-id"
      aria-label={`Copy ${label} ${value}`}
      title={`Copy ${label}`}
      onClick={async (e) => {
        e.preventDefault();
        e.stopPropagation();
        if (await copyText(value)) {
          setCopied(true);
          toast.success(`Copied ${label}`);
        }
      }}
      className={cn(
        "group/copy inline-flex min-w-0 cursor-pointer items-center gap-1 rounded-sm font-mono text-[0.92em] text-muted-foreground-2 tabular-nums outline-none transition-colors duration-100 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25",
        className,
      )}
    >
      <span className="min-w-0 truncate">{display ?? value}</span>
      {copied ? (
        <Check className="size-3 shrink-0 text-muted-foreground-1" />
      ) : (
        <Copy
          className={cn(
            "size-3 shrink-0 text-muted-foreground-3 transition-opacity duration-100",
            !iconAlways && "opacity-0 group-hover/copy:opacity-100 group-focus-visible/copy:opacity-100",
          )}
        />
      )}
    </button>
  );
}
