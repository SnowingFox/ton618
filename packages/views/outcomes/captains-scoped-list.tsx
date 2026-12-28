import * as React from "react";
import { Ellipsis, MessageSquare, Pencil, Pin, Plus, Settings2, Trash2 } from "lucide-react";
import {
  useAuthMe,
  useCaptains,
  useFleetSummary,
  useModels,
  useThreadAccess,
  type CaptainCard,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openEditCaptainDialog, openNewCaptainDialog } from "../captains/captain-dialog-store";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { askToDeleteCaptain } from "../captains/delete-captain-question";
import { formatRelativeTimeAgo } from "../common/format";
import { ListEmpty, ListGroup, ListLine, ListLineSkeleton, ScopeBar, ScopeLabel } from "../common/scoped-list";
import { captainRoutePath, useNavigation } from "../navigation";
import {
  CAPTAIN_SCOPES,
  captainRowMeta,
  captainRowScopeLabel,
  isRegularCaptain,
  matchesCaptainQuery,
  partitionCaptains,
  type CaptainListScope,
} from "./captains-scoped-model";

function CaptainOwnerAvatar({
  userId,
  name,
  avatarUrl,
}: {
  userId: string;
  name?: string;
  avatarUrl?: string;
}): React.JSX.Element {
  const label = name?.trim();
  const avatar = <PersonAvatar url={avatarUrl} seed={userId} size={16} />;
  if (!label) {
    return (
      <span data-slot="captain-owner-avatar" className="inline-flex shrink-0 items-center justify-center">
        {avatar}
      </span>
    );
  }
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            data-slot="captain-owner-avatar"
            aria-label={`Owned by ${label}`}
            className="inline-flex shrink-0 items-center justify-center"
          />
        }
      >
        {avatar}
      </TooltipTrigger>
      <TooltipContent>Owned by {label}</TooltipContent>
    </Tooltip>
  );
}

/**
 * `/captains` — Scoped list of regular Captains (`All | Yours | Workspace`), matching the
 * Issues / Devices / Projects Capy 0.13.1 list anatomy. Never shows workstreams or managed
 * connector agents (`captainKind === "connector"`).
 */
export function CaptainsScopedList({ search = "" }: { search?: string }): React.JSX.Element {
  const nav = useNavigation();
  const me = useAuthMe().data;
  const captainsQuery = useCaptains();
  const fleetQuery = useFleetSummary();
  const modelsQuery = useModels();
  const [scope, setScope] = React.useState<CaptainListScope>("All");

  const modelLabels = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const m of modelsQuery.data ?? []) {
      map.set(m.key, m.name || m.key);
    }
    return map;
  }, [modelsQuery.data]);

  // Prefer `/captains` list (includes visibility/owner metadata) and enrich live status from fleet summary.
  const captains = React.useMemo<CaptainCard[]>(() => {
    const fromList = captainsQuery.data ?? [];
    const fromFleet = fleetQuery.data?.captains ?? [];
    const fleetById = new Map(fromFleet.map((c) => [c.id, c]));
    if (fromList.length > 0) {
      return fromList.map((c) => {
        const live = fleetById.get(c.id);
        return live
          ? {
              ...c,
              status: live.status,
              crewCount: live.crewCount,
              openCrewCount: live.openCrewCount,
              needsYou: live.needsYou,
              lastActivityAt: live.lastActivityAt || c.lastActivityAt,
            }
          : c;
      });
    }
    return fromFleet;
  }, [captainsQuery.data, fleetQuery.data]);

  const regularAll = React.useMemo(() => captains.filter(isRegularCaptain), [captains]);
  const filtered = React.useMemo(
    () => regularAll.filter((c) => matchesCaptainQuery(c, search)),
    [regularAll, search],
  );
  const sections = React.useMemo(
    () => partitionCaptains(filtered, scope, me?.userId),
    [filtered, scope, me?.userId],
  );

  const loading = captainsQuery.isLoading && fleetQuery.isLoading && captains.length === 0;
  const hasError = captainsQuery.isError && fleetQuery.isError && captains.length === 0;
  const noVisibleRows = sections.yours.length + sections.workspace.length === 0;

  return (
    <div data-slot="captains-scoped-list" className="flex min-w-0 flex-col">
      <div className="sm:-mx-2">
        <ScopeBar
          label="Captain scope"
          scopes={CAPTAIN_SCOPES}
          value={scope}
          onChange={setScope}
        />
      </div>

      {loading ? (
        <div className="flex flex-col pt-1 sm:-mx-2">
          <Skeleton className="h-9 w-full rounded-(--radius-card)" />
          {[1, 2, 3].map((i) => (
            <ListLineSkeleton key={i} />
          ))}
        </div>
      ) : hasError ? (
        <div className="flex items-center justify-center gap-3 py-16 text-caption text-muted-foreground-2">
          Couldn’t load captains.
          <Button size="sm" variant="outline" onClick={() => void captainsQuery.refetch()}>
            Try again
          </Button>
        </div>
      ) : regularAll.length === 0 && !search.trim() ? (
        <ListEmpty
          slot="captains-empty"
          art={
            <div className="flex size-12 items-center justify-center rounded-xl bg-section">
              <CaptainAvatar name="Captain" seed="empty-captain" size={28} />
            </div>
          }
          text="Create a captain to keep its own memory and hand work to crew."
        >
          <Button variant="plate" size="sm" onClick={openNewCaptainDialog}>
            <Plus /> New captain
          </Button>
        </ListEmpty>
      ) : noVisibleRows ? (
        <div className="py-14 text-center text-caption text-muted-foreground-2">
          {search.trim()
            ? `No captains match “${search.trim()}”.`
            : scope === "Yours"
              ? "No personal captains yet."
              : "No workspace captains yet."}
        </div>
      ) : (
        <div className="flex flex-col pt-1 sm:-mx-2">
          <ListGroup title="Your captains" count={sections.yours.length}>
            {sections.yours.map((c) => (
              <CaptainListRow
                key={c.id}
                captain={c}
                viewerUserId={me?.userId}
                viewerName={me?.name}
                viewerAvatarUrl={me?.avatarUrl}
                modelLabel={c.modelKey ? modelLabels.get(c.modelKey) : undefined}
                onOpen={() => nav.push(captainRoutePath(c))}
              />
            ))}
          </ListGroup>
          <ListGroup title="Workspace captains" count={sections.workspace.length}>
            {sections.workspace.map((c) => (
              <CaptainListRow
                key={c.id}
                captain={c}
                viewerUserId={me?.userId}
                viewerName={me?.name}
                viewerAvatarUrl={me?.avatarUrl}
                modelLabel={c.modelKey ? modelLabels.get(c.modelKey) : undefined}
                onOpen={() => nav.push(captainRoutePath(c))}
              />
            ))}
          </ListGroup>
        </div>
      )}
    </div>
  );
}

function CaptainListRow({
  captain: c,
  viewerUserId,
  viewerName,
  viewerAvatarUrl,
  modelLabel,
  onOpen,
}: {
  captain: CaptainCard;
  viewerUserId?: string;
  viewerName?: string;
  viewerAvatarUrl?: string;
  modelLabel?: string;
  onOpen: () => void;
}): React.JSX.Element {
  const access = useThreadAccess(c);
  const working = c.status === "running";
  const isMe = Boolean(c.createdByUserId && viewerUserId && c.createdByUserId === viewerUserId);
  const ownerId = c.createdByUserId;
  const ownerName = c.ownerName?.trim() || (isMe ? viewerName?.trim() : undefined);
  const ownerAvatarUrl = c.ownerAvatarUrl || (isMe ? viewerAvatarUrl : undefined);

  const statusNode = working ? (
    <span className="inline-flex items-center gap-1.5 text-muted-foreground-1">
      <DotGridLoader size={8} label="Working" />
      <span>Working</span>
    </span>
  ) : c.needsYou ? (
    <span className="font-medium text-foreground">Needs you</span>
  ) : (
    formatRelativeTimeAgo(c.lastActivityAt)
  );

  const marks = (
    <>
      {c.pinned && <Pin aria-label="Pinned" className="size-3 shrink-0 text-muted-foreground-3" strokeWidth={1.55} />}
      {c.needsYou && (
        <span
          aria-hidden="true"
          className="size-1.5 shrink-0 rounded-full bg-foreground"
        />
      )}
    </>
  );

  return (
    <ListLine
      slot="captain-row"
      icon={
        <CaptainAvatar
          avatar={c.captainAvatar}
          name={c.title || "Captain"}
          seed={c.id}
          size={18}
        />
      }
      name={c.title || "Captain"}
      marks={marks}
      status={statusNode}
      meta={captainRowMeta(c, modelLabel)}
      scope={
        ownerId ? (
          <>
            <CaptainOwnerAvatar userId={ownerId} name={ownerName} avatarUrl={ownerAvatarUrl} />
            <span className="truncate">{captainRowScopeLabel(c, viewerUserId)}</span>
          </>
        ) : (
          <ScopeLabel scope={captainRowScopeLabel(c, viewerUserId)} />
        )
      }
      onOpen={onOpen}
      menu={
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={`Actions for ${c.title || "Captain"}`}
                className="text-muted-foreground-2"
              />
            }
          >
            <Ellipsis strokeWidth={1.55} />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-44 flat-overlay">
            <DropdownMenuItem onClick={onOpen}>
              <MessageSquare strokeWidth={1.55} /> Open chat
            </DropdownMenuItem>
            {access.canEdit && (
              <DropdownMenuItem onClick={() => openEditCaptainDialog(c.id)}>
                <Pencil strokeWidth={1.55} /> Edit
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onClick={() => openCaptainSettings(c.id, "general")}>
              <Settings2 strokeWidth={1.55} /> Settings
            </DropdownMenuItem>
            {access.canDelete && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onClick={() => askToDeleteCaptain(c)}>
                  <Trash2 strokeWidth={1.55} /> Delete
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      }
    />
  );
}
