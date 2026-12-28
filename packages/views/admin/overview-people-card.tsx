import * as React from "react";
import type { AdminUsagePerson } from "@ton618/core";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { formatTokenCount, formatUsd } from "../settings/usage/usage-model";
import { formatCount } from "./admin-format";
import { AdminCard } from "./admin-shared";
import { formatCloudMinutes } from "./overview-model";

const INITIAL_PEOPLE_ROWS = 10;

export function OverviewPeopleCard({
  people,
  totalPeople,
  showWorkspace,
  loading,
}: {
  people: readonly AdminUsagePerson[];
  totalPeople: number;
  showWorkspace: boolean;
  loading: boolean;
}): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(false);
  const visible = expanded ? people : people.slice(0, INITIAL_PEOPLE_ROWS);
  const hidden = people.length - visible.length;

  const aside = loading
    ? undefined
    : totalPeople > people.length
      ? `Top ${people.length} of ${formatCount(totalPeople)}`
      : totalPeople > 0
        ? `${formatCount(totalPeople)} active`
        : undefined;

  return (
    <AdminCard title="Usage by person" aside={aside}>
      {loading ? (
        <div className="flex flex-col divide-y-[0.5px] divide-border-1" aria-hidden="true">
          {[0, 1, 2, 3, 4].map((idx) => (
            <div key={idx} className="flex items-center justify-between gap-4 py-2.5">
              <div className="flex items-center gap-2.5">
                <Skeleton className="size-5 rounded-full" />
                <Skeleton className="h-3.5 w-28" />
              </div>
              <div className="flex items-center gap-6">
                <Skeleton className="h-3.5 w-12" />
                <Skeleton className="h-3.5 w-14" />
                <Skeleton className="h-3.5 w-14" />
                <Skeleton className="hidden h-3.5 w-16 sm:block" />
              </div>
            </div>
          ))}
        </div>
      ) : people.length === 0 ? (
        <div className="py-6 text-center text-caption text-muted-foreground-2">
          No user activity in this range.
        </div>
      ) : (
        <div className="flex flex-col gap-2.5">
          <div className="-mx-4 overflow-x-auto">
            <table className="w-full min-w-[600px] border-collapse text-left">
              <thead>
                <tr className="border-b-[0.5px] border-border-1 text-micro font-medium text-muted-foreground-2">
                  <th className="px-4 py-2 font-medium">Person</th>
                  <th className="px-3 py-2 text-right font-medium">Turns</th>
                  <th className="px-3 py-2 text-right font-medium">Tokens</th>
                  <th className="px-3 py-2 text-right font-medium">Model spend</th>
                  <th className="px-3 py-2 text-right font-medium">Cloud</th>
                  <th className="px-4 py-2 text-right font-medium">Last active</th>
                </tr>
              </thead>
              <tbody className="divide-y-[0.5px] divide-border-1 text-caption">
                {visible.map((p) => {
                  const liveParts: string[] = [];
                  if (p.runningSandboxes > 0) liveParts.push(`${p.runningSandboxes} live`);
                  if (p.pausedSandboxes > 0) liveParts.push(`${p.pausedSandboxes} paused`);
                  return (
                    <tr
                      key={p.userId}
                      data-slot="admin-person-row"
                      className="transition-colors hover:bg-secondary/35"
                    >
                      <td className="px-4 py-2.5">
                        <div className="flex min-w-0 items-center gap-2.5">
                          <PersonAvatar url={p.avatarUrl} seed={p.userId} size={20} />
                          <div className="flex min-w-0 flex-col">
                            <span className="truncate font-medium text-foreground">{p.name}</span>
                            {showWorkspace && p.workspaceName && (
                              <span className="truncate text-micro text-muted-foreground-3">
                                {p.workspaceName}
                              </span>
                            )}
                          </div>
                        </div>
                      </td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap text-foreground tabular-nums">
                        <span>{formatCount(p.turns)}</span>
                        {p.failedTurns > 0 && (
                          <span className="ml-1.5 text-micro text-muted-foreground-3">
                            · {formatCount(p.failedTurns)} err
                          </span>
                        )}
                      </td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap text-muted-foreground-1 tabular-nums">
                        {p.tokens > 0 ? formatTokenCount(p.tokens) : "—"}
                      </td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap font-medium text-foreground tabular-nums">
                        {p.modelSpendUsd > 0 ? formatUsd(p.modelSpendUsd) : "—"}
                      </td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap text-muted-foreground-1 tabular-nums">
                        <span>{formatCloudMinutes(p.cloudMinutes)}</span>
                        {liveParts.length > 0 && (
                          <span
                            className={cn(
                              "ml-1.5 text-micro",
                              p.runningSandboxes > 0 ? "text-foreground/75" : "text-muted-foreground-3",
                            )}
                          >
                            · {liveParts.join(", ")}
                          </span>
                        )}
                      </td>
                      <td className="px-4 py-2.5 text-right whitespace-nowrap text-micro text-muted-foreground-2 tabular-nums">
                        {p.lastActiveAt ? formatRelativeTimeAgo(p.lastActiveAt) : "—"}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {people.length > INITIAL_PEOPLE_ROWS && (
            <Pressable
              type="button"
              onClick={() => setExpanded((v) => !v)}
              className="w-fit cursor-pointer text-caption text-muted-foreground-2 hover:text-foreground"
            >
              {hidden > 0 ? `Show ${hidden} more` : "Show less"}
            </Pressable>
          )}
        </div>
      )}
    </AdminCard>
  );
}
