import * as React from "react";
import { useCloudKept, type CloudLeftover, type CloudSandbox } from "@ton618/core";
import { SettingsCard, SettingsSection, Skeleton } from "@ton618/ui";
import { formatUntil } from "../cloud/cloud-model";
import { CopyableId } from "../cloud/cloud-state";
import { formatRelativeTimeAgo } from "../common/format";
import { useNow } from "./admin-shared";

/**
 * What an operator should look at (TON-362): running sandboxes whose pause the service refuses, which end only at
 * their date, and those at a service that no live record owns, which the service's own retention removes.
 */
export function CloudKeptSection(): React.JSX.Element | null {
  const kept = useCloudKept();
  const now = useNow(60_000);
  const cantPause = kept.data?.cantPause ?? [];
  const leftovers = kept.data?.leftovers ?? [];
  const problems = kept.data?.problems ?? [];
  return (
    <SettingsSection
      title="Sandboxes to look at"
      description="Running ones that can't be paused, and ones that a service has without a live record here. They may have unsaved work, so they are kept."
    >
      <SettingsCard data-slot="cloud-kept">
        {kept.isLoading ? (
          <div aria-hidden className="flex h-10 items-center gap-3 px-4">
            <Skeleton className="h-3 w-40 rounded-[3px]" />
            <span className="flex-1" />
            <Skeleton className="h-3 w-24 rounded-[3px]" />
          </div>
        ) : kept.isError ? (
          <Note>Couldn't load them. {kept.error?.message}</Note>
        ) : (
          <>
            {cantPause.map((sb) => (
              <CantPauseRow key={sb.id} sandbox={sb} now={now} />
            ))}
            {leftovers.map((l) => (
              <LeftoverRow key={`${l.serviceId}:${l.providerRef}`} leftover={l} />
            ))}
            {problems.map((p) => (
              <Note key={p}>{p}</Note>
            ))}
            {cantPause.length + leftovers.length + problems.length === 0 && <Note>None.</Note>}
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function Note({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <p className="px-4 py-3 text-caption break-words text-muted-foreground-2">{children}</p>;
}

function Row({ id, what, detail, when }: { id: string; what: string; detail: string; when: string }): React.JSX.Element {
  return (
    <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-0.5 px-4 py-2 text-caption">
      <CopyableId value={id} label="Sandbox ID" className="shrink-0" />
      <span className="shrink-0 text-foreground/90">{what}</span>
      <span className="shrink-0 text-muted-foreground-2 tabular-nums md:order-last">{when}</span>
      <span className="min-w-0 break-words text-muted-foreground-2 max-md:basis-full md:flex-1">{detail}</span>
    </div>
  );
}

function CantPauseRow({ sandbox: sb, now }: { sandbox: CloudSandbox; now: number }): React.JSX.Element {
  return (
    <Row
      id={sb.id}
      what={`${sb.thread?.code || "Sandbox"} can't be paused`}
      detail={sb.pauseError ?? ""}
      when={sb.keepUntil ? `Ends ${formatUntil(sb.keepUntil, now)}` : ""}
    />
  );
}

function LeftoverRow({ leftover: l }: { leftover: CloudLeftover }): React.JSX.Element {
  return (
    <Row
      id={l.providerRef}
      what={l.state === "running" ? "No live record, still running" : "No live record, paused"}
      detail={[l.serviceName, l.sandboxId].filter(Boolean).join(" · ")}
      when={l.startedAt ? `Started ${formatRelativeTimeAgo(l.startedAt)}` : ""}
    />
  );
}
