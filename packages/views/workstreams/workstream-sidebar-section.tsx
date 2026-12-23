import * as React from "react";
import { Plus } from "lucide-react";
import { useWorkstreams, type Thread, type WorkstreamCard } from "@ton618/core";
import { Pressable,
  Button,
  DotGridLoader,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { CaptainRowSkeleton } from "../captains/captain-sidebar-section";
import { plainPreview } from "../captains/fleet-shared";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { AppLink, useNavigation, workstreamRoutePath } from "../navigation";
import { openNewWorkstreamDialog } from "./workstream-dialog-store";

/**
 * Sidebar "Workstreams" (TON-228), under Captains: team captains the caller is in. A row is the
 * workstream's face, name, a live line, and the people in it as a small stack.
 */
export function SidebarWorkstreamsSection({
  threads,
  onNavigate,
}: {
  /** Threads already loaded by the sidebar (live status). */
  threads: Thread[];
  onNavigate?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const query = useWorkstreams();
  const live = React.useMemo(() => {
    const byId = new Map(threads.map((t) => [t.id, t]));
    return (query.data ?? [])
      .filter((w) => !w.archived)
      .map((w) => {
        const t = byId.get(w.id);
        return t ? { ...w, status: t.status, title: t.title || w.title, lastActivityAt: t.lastActivityAt || w.lastActivityAt } : w;
      });
  }, [query.data, threads]);
  // Stable order (CLAUDE.md): pinned first, then creation order; never re-sorted by activity.
  const rows = React.useMemo(
    () =>
      [...live].sort((a, b) => {
        if (Boolean(a.pinned) !== Boolean(b.pinned)) return a.pinned ? -1 : 1;
        return Date.parse(a.createdAt) - Date.parse(b.createdAt);
      }),
    [live],
  );

  return (
    <div data-slot="sidebar-workstreams" className="flex flex-col gap-0.5">
      <div className="flex h-8 items-center justify-between pr-1 pl-2 text-caption font-medium text-foreground">
        <span>Workstreams</span>
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                onClick={openNewWorkstreamDialog}
                aria-label="New Workstream"
                className="size-5 text-muted-foreground-2 hover:text-foreground"
              />
            }
          >
            <Plus className="size-3.5" />
          </TooltipTrigger>
          <TooltipContent side="bottom">New Workstream</TooltipContent>
        </Tooltip>
      </div>

      {query.isPending ? (
        <div data-slot="sidebar-workstreams-loading" className="flex flex-col gap-0.5">
          <span className="sr-only">Loading workstreams</span>
          <CaptainRowSkeleton nameWidth="44%" previewWidth="70%" showCrew={false} />
        </div>
      ) : rows.length === 0 ? (
        // Multi-line clickable sidebar row (mirrors WorkstreamRow's AppLink geometry); intentionally
        // kept as a plain element rather than a single-line Button primitive.
        <Pressable
          type="button"
          onClick={openNewWorkstreamDialog}
          className="group/new flex cursor-pointer items-center gap-2 rounded-md py-1.5 pr-2 pl-1.5 text-left transition-colors hover:bg-secondary"
        >
          <span className="grid size-7 shrink-0 place-items-center rounded-[7px] border border-dashed border-border-3 text-muted-foreground-2 transition-colors group-hover/new:text-foreground">
            <Plus className="size-3.5" />
          </span>
          <span className="flex min-w-0 flex-col">
            <span className="text-caption text-foreground/85">New Workstream</span>
            <span className="truncate text-micro text-muted-foreground-3">A captain your team chats with</span>
          </span>
        </Pressable>
      ) : (
        rows.map((w) => (
          <WorkstreamRow key={w.id} ws={w} active={nav.pathname === workstreamRoutePath(w.id)} onNavigate={onNavigate} />
        ))
      )}
    </div>
  );
}

function WorkstreamRow({ ws, active, onNavigate }: { ws: WorkstreamCard; active: boolean; onNavigate?: () => void }) {
  const working = ws.status === "running";
  const waitingOnYou = ws.status === "awaiting_approval" || ws.status === "awaiting_plan" || ws.status === "awaiting_question";
  const needsYou = ws.needsYou || waitingOnYou;
  const name = ws.title || "Workstream";
  const preview = plainPreview(ws.preview);
  const members = ws.members ?? [];
  const faces = members.slice(0, 3);

  let secondary: React.ReactNode;
  if (needsYou) {
    secondary = (
      <span className="min-w-0 flex-1 truncate font-medium text-foreground">
        {waitingOnYou ? getThreadStatusMeta(ws.status).label : "Crew needs you"}
      </span>
    );
  } else if (working) {
    secondary = (
      <TextShimmer tone="secondary" className="min-w-0 flex-1 truncate">
        {preview || "Working…"}
      </TextShimmer>
    );
  } else {
    secondary = <span className="min-w-0 flex-1 truncate">{preview || "No messages yet"}</span>;
  }

  return (
    <div
      className={cn(
        "group/ws relative flex min-w-0 items-center overflow-hidden rounded-md transition-colors",
        active ? "bg-foreground/[0.055] dark:bg-white/[0.085]" : "hover:bg-row-hover",
      )}
    >
      <AppLink
        to={workstreamRoutePath(ws.id)}
          aria-current={active ? "page" : undefined}
        onClick={onNavigate}
        data-slot="workstream-row"
        className="flex min-w-0 flex-1 items-center h-[52px] gap-2.5 pr-2 pl-1.5 outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-ring/40"
      >
        <span className="relative flex shrink-0">
          <CaptainAvatar avatar={ws.captainAvatar} name={name} seed={ws.id} size={32} />
          {needsYou && (
            <span title="Needs you" className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-foreground ring-2 ring-chrome" />
          )}
          {working && !needsYou && (
            <span className="absolute -right-1 -bottom-1 grid size-3.5 place-items-center rounded-[4px] bg-chrome text-foreground/80 shadow-plate">
              <DotGridLoader size={8} label="Working" />
            </span>
          )}
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1">
            <span
              className={cn(
                "mask-fade-r min-w-0 flex-1 overflow-hidden text-[13px] leading-4 whitespace-nowrap",
                active || needsYou ? "font-medium text-foreground" : "text-foreground/85",
              )}
            >
              {name}
            </span>
            <span className="w-[44px] shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
              {formatRelativeTime(ws.lastActivityAt)}
            </span>
          </span>
          <span className="flex min-w-0 items-center gap-1 text-[11.5px] leading-4 text-muted-foreground-2">
            {secondary}
            {faces.length > 0 && (
              <span
                data-slot="workstream-faces"
                title={members.map((m) => m.name).join(", ")}
                className="ml-auto flex shrink-0 items-center pl-1"
              >
                {faces.map((m, i) => (
                  <PersonAvatar
                    key={m.userId}
                    url={m.avatarUrl}
                    seed={m.userId}
                    size={14}
                    className={cn("ring-[1.5px] ring-chrome", i > 0 && "-ml-1")}
                  />
                ))}
                {members.length > faces.length && (
                  <span className="ml-1 text-muted-foreground-3 tabular-nums">+{members.length - faces.length}</span>
                )}
              </span>
            )}
          </span>
        </span>
      </AppLink>
    </div>
  );
}
