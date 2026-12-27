import * as React from "react";
import { useCloudKept, useEndCloudLeftover, type CloudSandbox } from "@ton618/core";
import { Button, SettingsCard, SettingsSection, Skeleton, toast } from "@ton618/ui";
import { cloudServiceLabel, formatUntil } from "../cloud/cloud-model";
import { CopyableId } from "../cloud/cloud-state";
import { endSeen } from "../cloud/end-sandbox-warning";
import { formatRelativeTimeAgo } from "../common/format";
import { useNow } from "./admin-shared";
import { copyLimitText } from "./copy-limit-text";

/**
 * What an operator should look at (TON-362): sandboxes that can't be paused, those past their date whose work may
 * not be saved, and those that no thread uses any more. None of them is deleted by itself.
 */
export function CloudKeptSection(): React.JSX.Element {
  const kept = useCloudKept();
  const now = useNow(60_000);
  const { cantPause = [], cantSave = [], leftovers = [], waiting = 0, forPerson = 0, nearLimit = [], copies = [] } = kept.data ?? {};
  return (
    <SettingsSection
      title="Sandboxes to look at"
      description="They may have the only copy of somebody's work, so they are kept until somebody decides."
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
              <Row
                key={sb.id}
                sandbox={sb}
                what={`${sb.thread?.code || "Sandbox"} can't be paused`}
                detail={sb.pauseError}
                when={sb.keepUntil && `May end ${formatUntil(sb.keepUntil, now)}`}
              />
            ))}
            {cantSave.map((sb) => (
              <Row
                key={sb.id}
                sandbox={sb}
                what={`${sb.thread?.code || "Sandbox"} is past its date`}
                detail={sb.error || (sb.failure ? "Its work couldn't be saved" : "Its last save has no result yet")}
                when={sb.keepUntil && `Date was ${formatUntil(sb.keepUntil, now)}`}
              />
            ))}
            {leftovers.map((sb) => (
              <Row
                key={sb.id}
                sandbox={sb}
                what={sb.state === "running" ? "No thread uses it, still running" : "No thread uses it, paused"}
                detail={cloudServiceLabel(sb)}
                when={sb.requestedAt && `Found ${formatRelativeTimeAgo(sb.requestedAt)}`}
                action={<EndLeftover sandbox={sb} />}
              />
            ))}
            {waiting > 0 && (
              <Note>
                {waiting === 1
                  ? "1 more is past its date. It stays until its owner has seen what isn't saved, or ends it."
                  : `${waiting} more are past their dates. They stay until their owners have seen what isn't saved, or end them.`}
              </Note>
            )}
            {forPerson > 0 && (
              <Note>
                {forPerson === 1 ? "The work in 1 sandbox waits until its owner pushes it." : `The work in ${forPerson} sandboxes waits until their owners push it.`} ton618 can't do that on these Git hosts.
              </Note>
            )}
            {nearLimit.map((l) => (
              <Note key={l.serviceName}>
                {l.serviceName} keeps {l.kept} of at most {l.limit} sandboxes. At the limit nobody gets a new one there.
              </Note>
            ))}
            {cantPause.length + cantSave.length + leftovers.length + waiting + forPerson + nearLimit.length === 0 && <Note>None.</Note>}
            {copies.map((limit) => (
              <Note key={`${limit.serviceName} ${limit.reason}`}>{copyLimitText(limit)}</Note>
            ))}
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function Note({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <p className="px-4 py-3 text-caption break-words text-muted-foreground-2">{children}</p>;
}

function Row({ sandbox: sb, what, detail, when, action }: {
  sandbox: CloudSandbox;
  what: string;
  detail?: string;
  when?: string;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-0.5 px-4 py-2 text-caption">
      <CopyableId value={sb.id} label="Sandbox ID" className="shrink-0" />
      <span className="shrink-0 text-foreground/90">{what}</span>
      <span className="shrink-0 text-muted-foreground-2 tabular-nums md:order-last">{when}</span>
      {action && <span className="shrink-0 max-md:ml-auto md:order-last">{action}</span>}
      <span className="min-w-0 break-words text-muted-foreground-2 max-md:basis-full md:flex-1">{detail}</span>
    </div>
  );
}

/** Asks in place, and ends exactly the disk that was there when it asked. */
function EndLeftover({ sandbox }: { sandbox: CloudSandbox }): React.JSX.Element {
  const end = useEndCloudLeftover();
  const [seen, setSeen] = React.useState<ReturnType<typeof endSeen> | null>(null);
  if (!seen) {
    return (
      <Button variant="ghost" size="sm" onClick={() => setSeen(endSeen(sandbox))}>
        End
      </Button>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className="text-muted-foreground-2">All work in it is deleted</span>
      <Button variant="ghost" size="sm" disabled={end.isPending} onClick={() => setSeen(null)}>
        Cancel
      </Button>
      <Button
        variant="outline"
        intent="danger"
        size="sm"
        disabled={end.isPending}
        onClick={() =>
          end.mutate(
            seen,
            { onSuccess: () => toast.success("Ending sandbox"), onError: (e) => toast.error(e.message), onSettled: () => setSeen(null) },
          )
        }
      >
        End sandbox
      </Button>
    </span>
  );
}
