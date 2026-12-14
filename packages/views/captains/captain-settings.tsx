import * as React from "react";
import { BookText, Hash, Lock, Plug, Server, Settings2, Trash2, X } from "lucide-react";
import {
  useAuthMe,
  useCaptains,
  useDeleteThread,
  useUpdateCaptain,
  useUpdateThread,
  type CaptainAvatar as CaptainAvatarValue,
  type CaptainCard,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogTitle,
  GitHubLogo,
  Input,
  LarkLogo,
  SegmentedControl,
  SegmentedControlItem,
  Skeleton,
  Textarea,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainLarkPane } from "../settings/connectors/captain-lark-pane";
import { PHONE_SHEET } from "../settings/responsive";
import { useOptionalNavigation } from "../navigation";
import { InstructionsMemoryCard, SetupTab } from "../workspace-panel/setup-tab";
import { defaultCaptainAvatar } from "./captain-avatar";
import { AvatarEditor } from "./captain-dialog";
import {
  CAPTAIN_SETTINGS_PANES,
  closeCaptainSettings,
  setCaptainSettingsPane,
  useCaptainSettingsState,
  type CaptainSettingsPane,
} from "./captain-settings-store";

const PANE_META: Record<CaptainSettingsPane, { label: string; title: string; icon: React.ReactNode; description: (name: string) => string }> = {
  general: {
    label: "General",
    title: "General",
    icon: <Settings2 className="size-3.5" />,
    description: (name) => `How ${name} looks and introduces itself`,
  },
  instructions: {
    label: "Instructions",
    title: "Instructions",
    icon: <BookText className="size-3.5" />,
    description: (name) => `What ${name} is (SOUL), the rules its crew follows (CREW), notes and memory`,
  },
  sharing: {
    label: "Sharing",
    title: "Sharing",
    icon: <Lock className="size-3.5" />,
    description: (name) => `Who in this workspace can see ${name}`,
  },
  integrations: {
    label: "Integrations",
    title: "Integrations",
    icon: <Plug className="size-3.5" />,
    description: (name) => `Connect chat apps so people can message ${name} from them`,
  },
  environment: {
    label: "Environment",
    title: "Environment",
    icon: <Server className="size-3.5" />,
    description: (name) => `Where ${name} and its crew run, and the crew's model`,
  },
};

/**
 * Captain settings: one modal per captain with a pane list (General, Instructions, Sharing,
 * Integrations, Environment). Integrations holds Lark / Feishu today (GitHub and others later).
 * Opened from the captain header ⋯ menu, the Setup tab and the Lark integration page. Mounted
 * once in the shell.
 */
export function CaptainSettingsHost(): React.JSX.Element {
  const state = useCaptainSettingsState();
  return (
    <Dialog open={state.open} onOpenChange={(open) => !open && closeCaptainSettings()}>
      <DialogContent
        showCloseButton={false}
        className={cn(PHONE_SHEET, "flex flex-col gap-0 overflow-hidden p-0 sm:h-[min(640px,calc(100dvh-4rem))] sm:max-w-[820px]")}
      >
        {state.open && <CaptainSettings key={state.captainId} captainId={state.captainId} pane={state.pane} />}
      </DialogContent>
    </Dialog>
  );
}

function CaptainSettings({ captainId, pane }: { captainId: string; pane: CaptainSettingsPane }): React.JSX.Element {
  const captainsQuery = useCaptains();
  const captain = (captainsQuery.data ?? []).find((c) => c.id === captainId);
  const name = captain?.title || "Captain";
  const meta = PANE_META[pane];

  return (
    <div data-slot="captain-settings" className="flex h-full min-h-0 min-w-0 w-full flex-col sm:flex-row">
      <nav
        aria-label="Captain settings"
        className="flex shrink-0 gap-0.5 overflow-x-auto border-b-[0.5px] border-border-1 bg-sidebar/60 p-2 sm:w-[200px] sm:flex-col sm:overflow-visible sm:border-r-[0.5px] sm:border-b-0"
      >
        {CAPTAIN_SETTINGS_PANES.map((id) => {
          const m = PANE_META[id];
          const active = id === pane;
          return (
            <button
              key={id}
              type="button"
              aria-current={active ? "page" : undefined}
              data-pane={id}
              onClick={() => setCaptainSettingsPane(id)}
              className={cn(
                "flex h-7 shrink-0 cursor-pointer items-center gap-2 rounded-md px-2 text-caption transition-colors",
                active
                  ? "bg-secondary font-medium text-foreground"
                  : "text-muted-foreground-1 hover:bg-secondary/60 hover:text-foreground",
              )}
            >
              <span className="grid size-4 place-items-center text-muted-foreground-1">{m.icon}</span>
              {m.label}
            </button>
          );
        })}
      </nav>

      <section className="relative flex min-h-0 min-w-0 flex-1 flex-col">
        <header className="flex shrink-0 items-start justify-between gap-3 px-6 pt-5 pb-4">
          <div className="flex min-w-0 flex-col gap-0.5">
            <DialogTitle className="text-[17px] font-semibold tracking-[-0.015em] text-foreground">{meta.title}</DialogTitle>
            {captain ? (
              <p className="text-caption text-muted-foreground-2">{meta.description(name)}</p>
            ) : (
              <Skeleton className="h-3.5 w-64 rounded-[3px]" />
            )}
          </div>
          <Button type="button" variant="ghost" size="icon-sm" aria-label="Close" onClick={closeCaptainSettings}>
            <X className="size-4" />
          </Button>
        </header>
        <div className="min-h-0 flex-1 overflow-y-auto px-6 pb-6">
          {!captain ? (
            captainsQuery.isLoading ? (
              <PaneSkeleton />
            ) : (
              <p className="text-caption text-muted-foreground-2">This captain no longer exists.</p>
            )
          ) : pane === "general" ? (
            <GeneralPane captain={captain} />
          ) : pane === "instructions" ? (
            <InstructionsMemoryCard botId={captainId} />
          ) : pane === "sharing" ? (
            <SharingPane captain={captain} />
          ) : pane === "integrations" ? (
            <IntegrationsPane captainId={captainId} captainName={name} />
          ) : (
            <SetupTab botId={captainId} only="runtime" className="px-0 py-0" />
          )}
        </div>
      </section>
    </div>
  );
}

/**
 * Captain settings › Integrations: one section per chat app. Lark / Feishu keeps its TON-73
 * pane as is; more integrations get their own sections later.
 */
function IntegrationsPane({ captainId, captainName }: { captainId: string; captainName: string }): React.JSX.Element {
  return (
    <div data-slot="captain-integrations-pane" className="flex flex-col gap-5">
      <section data-integration="lark" className="flex flex-col gap-2">
        <h3 className="flex items-center gap-1.5 text-label font-medium text-foreground">
          <LarkLogo size={14} className="shrink-0" />
          Lark / Feishu
        </h3>
        <CaptainLarkPane captainId={captainId} captainName={captainName} />
      </section>
      <section data-integration="more" className="flex flex-col gap-2">
        <h3 className="text-label font-medium text-muted-foreground-2">More integrations</h3>
        <PaneCard>
          <div className="flex items-center gap-3 px-4 py-2.5">
            <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-1 bg-secondary/45">
              <GitHubLogo size={14} mono className="opacity-70" aria-hidden="true" />
            </span>
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="text-caption font-medium text-foreground/80">GitHub</span>
              <span className="truncate text-micro text-muted-foreground-3">
                Route issue and pull request @mentions off the main chat
              </span>
            </div>
            <span className="shrink-0 rounded-md border-[0.5px] border-border-1 px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground-3">
              Coming soon
            </span>
          </div>
          <div className="flex items-center gap-3 px-4 py-2.5">
            <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-1 bg-secondary/45">
              <Hash strokeWidth={1.75} className="size-3.5 text-muted-foreground-2" aria-hidden="true" />
            </span>
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="text-caption font-medium text-foreground/80">Slack</span>
              <span className="truncate text-micro text-muted-foreground-3">
                Sync channels, DMs, and threads with {captainName}
              </span>
            </div>
            <span className="shrink-0 rounded-md border-[0.5px] border-border-1 px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground-3">
              Coming soon
            </span>
          </div>
        </PaneCard>
      </section>
    </div>
  );
}

function PaneSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-3" aria-hidden="true">
      <Skeleton className="h-[72px] w-full rounded-lg" />
      <Skeleton className="h-[120px] w-full rounded-lg" />
    </div>
  );
}

function PaneCard({ children, className }: { children: React.ReactNode; className?: string }): React.JSX.Element {
  return (
    <section
      className={cn(
        "flex flex-col divide-y-[0.5px] divide-border-1 rounded-lg border-[0.5px] border-card-hairline bg-card shadow-card",
        className,
      )}
    >
      {children}
    </section>
  );
}

function GeneralPane({ captain }: { captain: CaptainCard }): React.JSX.Element {
  const nav = useOptionalNavigation();
  const update = useUpdateCaptain();
  const remove = useDeleteThread();
  const [name, setName] = React.useState(captain.title);
  const [description, setDescription] = React.useState(captain.captainDescription ?? "");
  const [avatar, setAvatar] = React.useState<CaptainAvatarValue>(captain.captainAvatar ?? defaultCaptainAvatar(captain.id));
  const [confirmDelete, setConfirmDelete] = React.useState(false);
  const dirty =
    name.trim() !== captain.title ||
    description.trim() !== (captain.captainDescription ?? "") ||
    JSON.stringify(avatar) !== JSON.stringify(captain.captainAvatar ?? defaultCaptainAvatar(captain.id));

  const save = () => {
    const trimmed = name.trim();
    if (!trimmed) {
      toast.error("Give the captain a name.");
      return;
    }
    update.mutate(
      { id: captain.id, patch: { name: trimmed, description: description.trim(), avatar } },
      {
        onSuccess: () => toast.success("Captain updated"),
        onError: (err) => toast.error(err.message || "Could not update captain"),
      },
    );
  };

  return (
    <div className="flex flex-col gap-4">
      <PaneCard>
        <div className="flex items-center gap-4 px-4 py-4">
          <AvatarEditor avatar={avatar} name={name} onChange={setAvatar} />
          <div className="flex min-w-0 flex-1 flex-col gap-1.5">
            <label htmlFor="captain-settings-name" className="text-micro text-muted-foreground-2">
              Name
            </label>
            <Input id="captain-settings-name" value={name} onChange={(e) => setName(e.target.value)} maxLength={80} />
          </div>
        </div>
        <div className="flex flex-col gap-1.5 px-4 py-3">
          <label htmlFor="captain-settings-description" className="text-micro text-muted-foreground-2">
            Description
          </label>
          <Textarea
            id="captain-settings-description"
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="What this captain looks after"
          />
        </div>
      </PaneCard>
      <div className="flex justify-end gap-2">
        {dirty && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => {
              setName(captain.title);
              setDescription(captain.captainDescription ?? "");
              setAvatar(captain.captainAvatar ?? defaultCaptainAvatar(captain.id));
            }}
          >
            Revert
          </Button>
        )}
        <Button type="button" size="sm" disabled={!dirty || update.isPending} onClick={save}>
          {update.isPending ? "Saving…" : "Save"}
        </Button>
      </div>

      <PaneCard>
        <div className="flex items-center justify-between gap-4 px-4 py-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">Delete captain</span>
            <span className="text-caption text-muted-foreground-2">
              Permanently remove {captain.title || "this captain"} and its conversation history.
            </span>
          </div>
          {confirmDelete ? (
            <div className="flex shrink-0 items-center gap-1.5">
              <Button type="button" variant="ghost" size="xs" onClick={() => setConfirmDelete(false)}>
                Cancel
              </Button>
              <Button
                type="button"
                variant="destructive"
                size="xs"
                disabled={remove.isPending}
                onClick={() =>
                  remove.mutate(captain.id, {
                    onSuccess: () => {
                      toast.success("Captain deleted");
                      closeCaptainSettings();
                      nav?.push("/fleet");
                    },
                    onError: (err) => toast.error(err.message || "Couldn't delete captain"),
                  })
                }
              >
                {remove.isPending ? "Deleting…" : "Confirm delete"}
              </Button>
            </div>
          ) : (
            <Button
              type="button"
              variant="outline"
              size="xs"
              className="shrink-0 text-destructive hover:text-destructive"
              onClick={() => setConfirmDelete(true)}
            >
              <Trash2 strokeWidth={1.75} className="size-3" />
              Delete
            </Button>
          )}
        </div>
      </PaneCard>
    </div>
  );
}

function SharingPane({ captain }: { captain: CaptainCard }): React.JSX.Element {
  const me = useAuthMe();
  const update = useUpdateThread();
  const visibility = captain.visibility ?? "workspace";
  // Only the creator can change it (the server ignores anyone else).
  const canEdit = !captain.createdByUserId || captain.createdByUserId === me.data?.userId;
  const options = [
    { id: "workspace" as const, label: "Workspace", hint: "Everyone in this workspace can see and message this captain." },
    { id: "private" as const, label: "Only me", hint: "Only you see this captain and its crew." },
  ];
  const current = options.find((o) => o.id === visibility) ?? options[0]!;
  return (
    <PaneCard>
      <div className="flex items-center justify-between gap-4 px-4 py-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">Visibility</span>
          <span className="text-caption text-muted-foreground-2">{current.hint}</span>
        </div>
        <SegmentedControl aria-label="Visibility">
          {options.map((o) => (
            <SegmentedControlItem
              key={o.id}
              active={visibility === o.id}
              size="sm"
              disabled={!canEdit || update.isPending}
              onClick={() =>
                visibility !== o.id &&
                update.mutate(
                  { id: captain.id, patch: { visibility: o.id } },
                  {
                    onSuccess: () => toast.success(`Visibility set to ${o.label}`),
                    onError: (err) => toast.error(err.message),
                  },
                )
              }
            >
              {o.label}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>
      </div>
      {!canEdit && <p className="px-4 py-2.5 text-caption text-muted-foreground-3">Only the person who created this captain can change it.</p>}
    </PaneCard>
  );
}
