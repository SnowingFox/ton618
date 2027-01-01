import * as React from "react";
import {
  Archive,
  ArrowDownLeft,
  BookText,
  CalendarClock,
  Database,
  Globe,
  Hexagon,
  Lock,
  MessagesSquare,
  Trash2,
  UserRound,
} from "lucide-react";
import {
  isConnectorAgent,
  isWorkstream,
  useBotCard,
  useBootstrap,
  useCaptains,
  useConnectorAgents,
  useThreadAccess,
  useUpdateCaptain,
  useUpdateThread,
  type CaptainCard,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Input,
  SectionLabel,
  SettingsCard,
  SettingsDialog,
  SettingsDialogHeader,
  SettingsDialogNav,
  SettingsDialogPane,
  SettingsRow,
  Skeleton,
  Switch,
  Textarea,
  toast,
  type SettingsNavItem,
} from "@ton618/ui";
import { undelivered } from "../common/undelivered-messages";
import { CaptainAutomationsPane } from "../automations/captain-automations-pane";
import { useNavigation } from "../navigation";
import { CaptainLarkPane } from "../settings/connectors/captain-lark-pane";
import { WorkstreamLarkSettingsPane } from "../workstreams/workstream-lark-dialog";
import { ThreadSharePanel } from "../thread/thread-share-popover";
import { InstructionsMemoryCard, SetupTab } from "../workspace-panel/setup-tab";
import { CaptainAvatar } from "./captain-avatar";
import { useHeaderAvatar } from "./use-header-avatar";
import { AvatarEditor } from "./captain-dialog";
import {
  CAPTAIN_SETTINGS_PANES,
  closeCaptainSettings,
  setCaptainSettingsPane,
  useCaptainSettingsState,
  type CaptainSettingsPane,
} from "./captain-settings-store";
import { askToDeleteCaptain } from "./delete-captain-question";

/** Nav labels and line icons, in Capy's order (TON-170, ref-1). */
export const CAPTAIN_SETTINGS_NAV: Record<CaptainSettingsPane, { label: string; icon: React.ReactNode }> = {
  general: { label: "General", icon: <Hexagon /> },
  instructions: { label: "Instructions", icon: <BookText /> },
  sharing: { label: "Sharing", icon: <UserRound /> },
  integrations: { label: "Integrations", icon: <MessagesSquare /> },
  automations: { label: "Automations", icon: <CalendarClock /> },
  environment: { label: "Environment", icon: <Database /> },
};

const NAV_ITEMS: readonly SettingsNavItem<CaptainSettingsPane>[] = CAPTAIN_SETTINGS_PANES.map((id) => ({
  id,
  ...CAPTAIN_SETTINGS_NAV[id],
}));

/**
 * The scope line under the name: who can see this captain. A private captain with editors is
 * shared with them (a workstream's members, TON-228): "3 people", never "Only you".
 */
export function captainScopeLabel(
  visibility: string | undefined,
  workspaceName: string | undefined,
  editorCount = 0,
): string {
  if (visibility === "private") return editorCount > 0 ? `${editorCount + 1} people` : "Only you";
  return workspaceName ? `Everyone at ${workspaceName}` : "Everyone in this workspace";
}

/**
 * Captain settings (TON-170, Capy ref-1): one modal per captain. Left nav General / Instructions
 * / Sharing / Integrations (Lark) / Automations (TON-168) / Environment; the pane opens with the
 * captain's avatar, name and scope. Opened from the ⋯ menu, the Setup tab and the Lark pages;
 * mounted once in the shell.
 */
export function CaptainSettingsHost(): React.JSX.Element {
  const state = useCaptainSettingsState();
  return (
    <SettingsDialog open={state.open} onOpenChange={(open) => !open && closeCaptainSettings()}>
      {state.open && <CaptainSettings key={state.captainId} captainId={state.captainId} pane={state.pane} />}
    </SettingsDialog>
  );
}

/** Integrations settings live on managed connector agents and workstreams, not regular captains (TON-606). */
export function captainHasIntegrationsPane(
  captain: { isCaptain?: boolean; captainKind?: string } | undefined,
): boolean {
  if (!captain) return false;
  return (
    isWorkstream(captain) ||
    isConnectorAgent(captain) ||
    captain.captainKind === "workstream" ||
    captain.captainKind === "connector"
  );
}

export function captainSettingsNavItems(
  captain: { captainKind?: string } | undefined,
): readonly SettingsNavItem<CaptainSettingsPane>[] {
  return captainHasIntegrationsPane(captain)
    ? NAV_ITEMS
    : NAV_ITEMS.filter((item) => item.id !== "integrations");
}

export function resolveCaptainSettingsPane(
  captain: { captainKind?: string } | undefined,
  pane: CaptainSettingsPane,
): CaptainSettingsPane {
  return !captainHasIntegrationsPane(captain) && pane === "integrations" ? "general" : pane;
}

function CaptainSettings({ captainId, pane }: { captainId: string; pane: CaptainSettingsPane }): React.JSX.Element {
  const captainsQuery = useCaptains();
  const connectorAgentsQuery = useConnectorAgents();
  const listed =
    (captainsQuery.data ?? []).find((c) => c.id === captainId) ??
    (connectorAgentsQuery.data ?? []).find((c) => c.id === captainId);
  const missingFromLists =
    !listed && !captainsQuery.isLoading && !connectorAgentsQuery.isLoading;
  const cardQuery = useBotCard(missingFromLists ? captainId : null);
  const captain = listed ?? cardQuery.data;
  const loadingCaptain =
    captainsQuery.isLoading || connectorAgentsQuery.isLoading || (missingFromLists && cardQuery.isLoading);
  const bootstrap = useBootstrap();
  const access = useThreadAccess(captain);
  const name = captain?.title || "Captain";
  const workspaceName = bootstrap.data?.workspace?.name;
  const isPrivate = captain?.visibility === "private";
  const navItems = React.useMemo(() => captainSettingsNavItems(captain), [captain]);
  const activePane = resolveCaptainSettingsPane(captain, pane);

  return (
    <>
      <SettingsDialogNav
        label="Captain settings"
        items={navItems}
        active={activePane}
        onSelect={(id) => setCaptainSettingsPane(id)}
      />
      <SettingsDialogPane paneKey={activePane}>
        {captain ? (
          <SettingsDialogHeader
            avatar={<HeaderAvatar captain={captain} canEdit={access.canEdit} />}
            title={name}
            scope={
              <>
                {isPrivate ? <Lock /> : <Globe />}
                <span className="truncate">{captainScopeLabel(captain.visibility, workspaceName, captain.editorUserIds?.length ?? 0)}</span>
              </>
            }
          />
        ) : (
          <HeaderSkeleton />
        )}
        {!captain ? (
          loadingCaptain ? (
            <PaneSkeleton />
          ) : (
            <p className="text-label text-muted-foreground-2">This captain no longer exists.</p>
          )
        ) : activePane === "general" ? (
          <GeneralPane captain={captain} canEdit={access.canEdit} canDelete={access.canDelete} canArchive={access.canArchive} />
        ) : activePane === "instructions" ? (
          <PaneSection label="Files">
            <InstructionsMemoryCard botId={captainId} />
          </PaneSection>
        ) : activePane === "sharing" ? (
          <PaneSection label="People">
            <SettingsCard>
              <ThreadSharePanel thread={captain} />
            </SettingsCard>
          </PaneSection>
        ) : activePane === "integrations" ? (
          <div data-slot="captain-integrations-pane">
            {isWorkstream(captain) ? (
              <WorkstreamLarkSettingsPane
                workstreamId={captainId}
                workstreamName={name}
                onCloseSettings={closeCaptainSettings}
              />
            ) : (
              <CaptainLarkPane captainId={captainId} captainName={name} />
            )}
          </div>
        ) : activePane === "automations" ? (
          <CaptainAutomationsPane captainId={captainId} canEdit={access.canEdit} />
        ) : (
          <SetupTab botId={captainId} only="runtime" className="px-0 py-0" />
        )}
      </SettingsDialogPane>
    </>
  );
}

/** The header picture: click to pick a face and background; each pick saves at once. */
function HeaderAvatar({ captain, canEdit }: { captain: CaptainCard; canEdit: boolean }): React.JSX.Element {
  const picture = useHeaderAvatar(captain);
  if (!canEdit) return <CaptainAvatar avatar={picture.saved} name={captain.title} seed={captain.id} size={48} />;
  return (
    <AvatarEditor
      avatar={picture.shown}
      name={captain.title}
      size={48}
      onChange={picture.onChange}
      onBackgroundChange={picture.onBackgroundChange}
    />
  );
}

function PaneSection({ label, action, children }: { label: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <SectionLabel action={action}>{label}</SectionLabel>
      {children}
    </section>
  );
}

function HeaderSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3.5" aria-hidden="true">
      <Skeleton className="size-12 rounded-[12px]" />
      <div className="flex flex-col gap-1.5">
        <Skeleton className="h-5 w-36 rounded-[4px]" />
        <Skeleton className="h-3.5 w-48 rounded-[3px]" />
      </div>
    </div>
  );
}

function PaneSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6" aria-hidden="true">
      <div className="flex flex-col gap-2">
        <Skeleton className="h-4 w-16 rounded-[3px]" />
        <Skeleton className="h-[188px] w-full rounded-[var(--radius-card)]" />
      </div>
      <div className="flex flex-col gap-2">
        <Skeleton className="h-4 w-20 rounded-[3px]" />
        <Skeleton className="h-[72px] w-full rounded-[var(--radius-card)]" />
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* General                                                                     */
/* -------------------------------------------------------------------------- */

/**
 * General (Capy ref-1): the picture lives on the header avatar; Profile (Name, Description),
 * Organize (Pin), then Remove (turn back into a thread, archive, delete). Owner-only fields are read-only
 * for viewers; archive is open to anyone who can see it (Capy permissions split, TON-116 rules).
 * Alias, Folders and Tags have no backend in ton618 yet, so they are not shown.
 */
function GeneralPane({
  captain,
  canEdit,
  canDelete,
  canArchive,
}: {
  captain: CaptainCard;
  canEdit: boolean;
  canDelete: boolean;
  canArchive: boolean;
}): React.JSX.Element {
  const update = useUpdateCaptain();
  const [name, setName] = React.useState(captain.title);
  const [description, setDescription] = React.useState(captain.captainDescription ?? "");
  const dirty = name.trim() !== captain.title || description.trim() !== (captain.captainDescription ?? "");

  const save = () => {
    const trimmed = name.trim();
    if (!trimmed) {
      toast.error("Give the captain a name.");
      return;
    }
    update.mutate(
      { id: captain.id, patch: { name: trimmed, description: description.trim() } },
      {
        onSuccess: () => toast.success("Saved"),
        onError: (err) => toast.error(err.message || "Couldn’t save"),
      },
    );
  };

  return (
    <>
      <PaneSection label="Profile">
        <SettingsCard>
          <SettingsRow
            size="roomy"
            title="Name"
            description="How it shows in the sidebar and chats"
            control={
              <Input
                aria-label="Name"
                value={name}
                disabled={!canEdit}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && dirty) save();
                }}
                maxLength={80}
                className="w-40 sm:w-60"
              />
            }
          />
          <SettingsRow size="roomy" stacked title="Description" description="Shows under its name everywhere">
            <Textarea
              aria-label="Description"
              rows={3}
              value={description}
              disabled={!canEdit}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Whose captain this is and what it looks after"
              className="-mt-1 min-h-[76px] resize-y"
            />
          </SettingsRow>
        </SettingsCard>
        {canEdit && (
          <div className="flex h-7 items-center justify-end gap-1.5">
            {dirty && (
              <>
                <span className="mr-auto text-caption text-muted-foreground-3">Unsaved changes</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setName(captain.title);
                    setDescription(captain.captainDescription ?? "");
                  }}
                >
                  Revert
                </Button>
              </>
            )}
            <Button type="button" variant="plate" size="sm" disabled={!dirty || update.isPending} onClick={save}>
              {update.isPending ? "Saving…" : "Save"}
            </Button>
          </div>
        )}
      </PaneSection>

      <OrganizeSection captain={captain} canEdit={canEdit} />

      <DriveSection captain={captain} canEdit={canEdit} />

      {(canEdit || canArchive || canDelete) && (
        <RemoveSection captain={captain} canEdit={canEdit} canArchive={canArchive} canDelete={canDelete} />
      )}
    </>
  );
}

function OrganizeSection({ captain, canEdit }: { captain: CaptainCard; canEdit: boolean }): React.JSX.Element {
  const updateThread = useUpdateThread();
  return (
    <PaneSection label="Organize">
      <SettingsCard>
        <SettingsRow
          size="roomy"
          title="Pin"
          description="Keep it at the top of your lists"
          control={
            <Switch
              aria-label="Pin"
              checked={Boolean(captain.pinned)}
              disabled={!canEdit || updateThread.isPending}
              onCheckedChange={(pinned) =>
                updateThread.mutate(
                  { id: captain.id, patch: { pinned } },
                  { onError: (err) => toast.error(err.message) },
                )
              }
            />
          }
        />
      </SettingsCard>
    </PaneSection>
  );
}

function DriveSection({ captain, canEdit }: { captain: CaptainCard; canEdit: boolean }): React.JSX.Element {
  const updateCaptain = useUpdateCaptain();
  const saved = captain.botConfig?.autoSaveUploadsToDrive ?? true;
  const [optimistic, setOptimistic] = React.useState<boolean | null>(null);
  const checked = optimistic ?? saved;

  return (
    <PaneSection label="Drive">
      <SettingsCard data-slot="captain-settings-drive-card">
        <SettingsRow
          size="roomy"
          title="Save uploads to Drive"
          description="Automatically save pasted images and files to owner/YYYY-MM-DD/ in Captain Drive"
          control={
            <Switch
              aria-label="Save uploads to Drive"
              checked={checked}
              disabled={!canEdit || updateCaptain.isPending}
              onCheckedChange={(next) => {
                setOptimistic(next);
                updateCaptain.mutate(
                  {
                    id: captain.id,
                    patch: {
                      botConfig: {
                        ...(captain.botConfig ?? {}),
                        autoSaveUploadsToDrive: next,
                      },
                    },
                  },
                  {
                    onSettled: () => setOptimistic(null),
                    onError: (err) => toast.error(err.message || "Couldn’t update Drive setting"),
                  },
                );
              }}
            />
          }
        />
      </SettingsCard>
    </PaneSection>
  );
}

function RemoveSection({
  captain,
  canEdit,
  canArchive,
  canDelete,
}: {
  captain: CaptainCard;
  canEdit: boolean;
  canArchive: boolean;
  canDelete: boolean;
}): React.JSX.Element {
  const nav = useNavigation();
  const update = useUpdateCaptain();
  const [confirmDemote, setConfirmDemote] = React.useState(false);

  const archive = () =>
    update.mutate(
      { id: captain.id, patch: { archived: !captain.archived } },
      {
        onSuccess: (card) => {
          toast.success(captain.archived ? "Captain restored" : "Captain archived", undelivered(card));
          if (!captain.archived) closeCaptainSettings();
        },
        onError: (err) => toast.error(err.message || "Couldn’t archive"),
      },
    );
  const demote = () =>
    update.mutate(
      { id: captain.id, patch: { isCaptain: false } },
      {
        onSuccess: (card) => {
          setConfirmDemote(false);
          closeCaptainSettings();
          toast.success("Turned back into a thread", undelivered(card));
          nav.push(`/threads/${captain.id}`);
        },
        onError: (err) => toast.error(err.message || "Couldn’t change it"),
      },
    );

  return (
    <PaneSection label="Remove">
      <SettingsCard>
        {canEdit && (
          <SettingsRow
            size="roomy"
            title="Turn back into a thread"
            description="Keeps the chat; its crew becomes ordinary threads"
            control={
              <Button type="button" variant="ghost" size="sm" onClick={() => setConfirmDemote(true)}>
                <ArrowDownLeft />
                Turn back
              </Button>
            }
          />
        )}
        {canArchive && (
          <SettingsRow
            size="roomy"
            title={captain.archived ? "Restore" : "Archive"}
            description={captain.archived ? "Bring it back to the sidebar" : "Hide it and its crew; restore any time"}
            control={
              <Button type="button" variant="ghost" size="sm" disabled={update.isPending} onClick={archive}>
                <Archive />
                {captain.archived ? "Restore" : "Archive"}
              </Button>
            }
          />
        )}
        {canDelete && (
          <SettingsRow
            size="roomy"
            title="Delete"
            description="Deletes its chat, memory and files; crew is archived"
            control={
              <Button type="button" variant="destructiveGhost" size="sm" onClick={() => askToDeleteCaptain(captain)}>
                <Trash2 />
                Delete
              </Button>
            }
          />
        )}
      </SettingsCard>

      <Dialog open={confirmDemote} onOpenChange={setConfirmDemote}>
        <DialogContent forceBackdrop className="sm:max-w-[380px]">
          <DialogTitle className="truncate pr-6">Turn {captain.title} back into a thread?</DialogTitle>
          <DialogDescription>
            It stops being a captain. The chat stays, and its crew becomes ordinary threads.
          </DialogDescription>
          <DialogFooter>
            <Button variant="ghost" size="sm" onClick={() => setConfirmDemote(false)}>
              Cancel
            </Button>
            <Button variant="outline" size="sm" disabled={update.isPending} onClick={demote}>
              Turn back
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </PaneSection>
  );
}
