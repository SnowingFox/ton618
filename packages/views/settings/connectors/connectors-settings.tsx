import * as React from "react";
import { Github, MessageCircle, Pencil, Plus, Trash2, Zap } from "lucide-react";
import {
  useCaptains,
  useConnectors,
  useCreateConnector,
  useDeleteConnector,
  useGitHubStatus,
  useTestConnector,
  useUpdateConnector,
  type Connector,
  type ConnectorKind,
  type LarkDomain,
} from "@ton618/core";
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Switch,
  Textarea,
  toast,
} from "@ton618/ui";
import { SettingsPageHeader, StatusDot } from "../settings-page-header";
import {
  connectorStatusView,
  connectorSummary,
  draftFromConnector,
  draftToCreateInput,
  draftToUpdateInput,
  emptyDraft,
  validateDraft,
  type ConnectorDraft,
} from "./connector-form";

type DialogState =
  | { mode: "create"; kind: ConnectorKind }
  | { mode: "edit"; connector: Connector }
  | null;

export function ConnectorsSettings(): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const [dialog, setDialog] = React.useState<DialogState>(null);
  const connectors = connectorsQuery.data ?? [];

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="Connectors"
        description="Route Lark chats and GitHub issues or pull requests to a bot. Bots reply with `ton connectors reply`."
        actions={
          <>
            <Button size="sm" variant="outline" onClick={() => setDialog({ mode: "create", kind: "github" })}>
              <Github className="size-3.5" />
              <span>Add GitHub</span>
            </Button>
            <Button size="sm" onClick={() => setDialog({ mode: "create", kind: "lark" })}>
              <Plus className="size-3.5" />
              <span>Add Lark</span>
            </Button>
          </>
        }
      />

      <SettingsSection title="Connectors">
        <SettingsCard>
          {connectorsQuery.isLoading ? (
            <ConnectorRowsSkeleton />
          ) : connectors.length === 0 ? (
            <div className="px-4 py-10 text-center text-caption text-muted-foreground-2">
              No connectors yet. Add a Lark app or GitHub repositories and pick the bot that answers.
            </div>
          ) : (
            connectors.map((c) => (
              <ConnectorRow key={c.id} connector={c} onEdit={() => setDialog({ mode: "edit", connector: c })} />
            ))
          )}
        </SettingsCard>
      </SettingsSection>

      <SettingsSection
        title="How it works"
        description="Messages reach the bot as `[via lark|github · conversation <id> · from <sender> · <where>]` followed by the text."
      >
        <SettingsCard>
          <SettingsRow
            icon={<MessageCircle className="size-4" />}
            title="Lark (Feishu)"
            description="Long connection, no public URL. Direct messages always reach the bot; in groups only @-mentions do. Only allowed users are heard."
          />
          <SettingsRow
            icon={<Github className="size-4" />}
            title="GitHub"
            description="Polls the repositories every ~45 s through your `gh` login. New issues, PRs and comments that contain the trigger word from an allowed login reach the bot; replies are comments with a hidden marker."
          />
        </SettingsCard>
      </SettingsSection>

      {dialog && (
        <ConnectorDialog
          key={dialog.mode === "edit" ? dialog.connector.id : `new-${dialog.kind}`}
          state={dialog}
          onClose={() => setDialog(null)}
        />
      )}
    </div>
  );
}

function ConnectorRowsSkeleton(): React.JSX.Element {
  return (
    <>
      {[0, 1].map((i) => (
        <div key={i} className="flex items-center justify-between gap-4 px-4 py-3">
          <div className="flex min-w-0 items-start gap-2.5">
            <Skeleton className="mt-0.5 size-4" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-40" />
              <Skeleton className="h-3 w-64" />
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Skeleton className="h-6 w-12" />
            <Skeleton className="h-[18px] w-8 rounded-full" />
          </div>
        </div>
      ))}
    </>
  );
}

function ConnectorRow({ connector: c, onEdit }: { connector: Connector; onEdit: () => void }): React.JSX.Element {
  const update = useUpdateConnector();
  const remove = useDeleteConnector();
  const test = useTestConnector();
  const status = connectorStatusView(c);
  const detail = c.lastError || c.notice;

  return (
    <SettingsRow
      icon={c.kind === "lark" ? <MessageCircle className="size-4" /> : <Github className="size-4" />}
      title={
        <span className="inline-flex min-w-0 flex-wrap items-center gap-2">
          <span className="truncate">{c.name}</span>
          <Badge variant="outline" className="font-mono text-[10px]">
            {c.kind}
          </Badge>
          <span className="inline-flex items-center gap-1.5 text-caption font-normal text-muted-foreground-2">
            <StatusDot tone={status.tone} />
            {status.label}
          </span>
        </span>
      }
      description={
        <span className="flex flex-col gap-0.5">
          <span>
            {connectorSummary(c)} · bot <span className="text-foreground">{c.botName || c.botId.slice(0, 8)}</span>
          </span>
          {detail && (
            <span className={c.lastError ? "text-destructive" : "text-muted-foreground-2"}>{detail}</span>
          )}
        </span>
      }
      control={
        <div className="flex items-center gap-1.5">
          <Button
            type="button"
            variant="outline"
            size="xs"
            disabled={test.isPending}
            onClick={() =>
              test.mutate(c.id, {
                onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
                onError: (err) => toast.error(err.message),
              })
            }
          >
            <Zap className="size-3" />
            {test.isPending ? "Testing…" : "Test"}
          </Button>
          <Button type="button" variant="ghost" size="icon-xs" aria-label={`Edit ${c.name}`} onClick={onEdit}>
            <Pencil className="size-3.5" />
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={`Remove ${c.name}`}
            onClick={() =>
              remove.mutate(c.id, {
                onSuccess: () => toast.success(`Removed "${c.name}"`),
                onError: (err) => toast.error(err.message),
              })
            }
          >
            <Trash2 className="size-3.5 text-destructive" />
          </Button>
          <Switch
            checked={c.enabled}
            aria-label={c.enabled ? "Disable connector" : "Enable connector"}
            onCheckedChange={(checked) =>
              update.mutate(
                { id: c.id, patch: { enabled: Boolean(checked) } },
                { onError: (err) => toast.error(err.message) },
              )
            }
          />
        </div>
      }
    />
  );
}

function ConnectorDialog({ state, onClose }: { state: NonNullable<DialogState>; onClose: () => void }): React.JSX.Element {
  const editing = state.mode === "edit";
  const captainsQuery = useCaptains();
  const ghStatus = useGitHubStatus({ enabled: !editing && state.kind === "github" });
  const create = useCreateConnector();
  const update = useUpdateConnector();
  const bots = (captainsQuery.data ?? []).filter((b) => !b.archived);

  const [draft, setDraft] = React.useState<ConnectorDraft>(() =>
    state.mode === "edit" ? draftFromConnector(state.connector) : emptyDraft(state.kind),
  );
  const set = <K extends keyof ConnectorDraft>(key: K, value: ConnectorDraft[K]) =>
    setDraft((d) => ({ ...d, [key]: value }));

  // Pre-select the only bot, and pre-fill allowed logins with the gh account.
  const onlyBotId = bots.length === 1 ? bots[0]?.id : undefined;
  React.useEffect(() => {
    if (onlyBotId) setDraft((d) => (d.botId ? d : { ...d, botId: onlyBotId }));
  }, [onlyBotId]);
  const ghLogin = ghStatus.data?.username ?? "";
  React.useEffect(() => {
    if (editing || !ghLogin) return;
    setDraft((d) =>
      d.kind === "github" && !d.githubAllowedLogins ? { ...d, githubAllowedLogins: ghLogin } : d,
    );
  }, [editing, ghLogin]);

  const pending = create.isPending || update.isPending;
  const kindLabel = draft.kind === "lark" ? "Lark" : "GitHub";

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const problem = validateDraft(draft, editing);
    if (problem) {
      toast.error(problem);
      return;
    }
    const done = {
      onSuccess: () => {
        toast.success(editing ? "Connector saved" : `Added ${kindLabel} connector`);
        onClose();
      },
      onError: (err: Error) => toast.error(err.message),
    };
    if (state.mode === "edit") {
      update.mutate({ id: state.connector.id, patch: draftToUpdateInput(draft) }, done);
    } else {
      create.mutate(draftToCreateInput(draft), done);
    }
  };

  const selectedBot = bots.find((b) => b.id === draft.botId);

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{editing ? `Edit ${kindLabel} connector` : `Add ${kindLabel} connector`}</DialogTitle>
            <DialogDescription>
              {draft.kind === "lark"
                ? "Use a self-built app with the Bot capability and long-connection event delivery."
                : "Uses this machine's `gh` login to read and comment."}
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-3">
            <div className="grid grid-cols-2 gap-3">
              <Field label="Name" htmlFor="conn-name">
                <Input id="conn-name" value={draft.name} onChange={(e) => set("name", e.target.value)} placeholder={kindLabel} />
              </Field>
              <Field label="Bot" htmlFor="conn-bot">
                {captainsQuery.isLoading ? (
                  <Skeleton className="h-[var(--button-height-default)] w-full" />
                ) : (
                  <Select value={draft.botId || null} onValueChange={(v) => v && set("botId", String(v))}>
                    <SelectTrigger id="conn-bot" className="w-full">
                      <SelectValue>{selectedBot?.title ?? (bots.length === 0 ? "No bots yet" : "Pick a bot")}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      {bots.map((b) => (
                        <SelectItem key={b.id} value={b.id}>
                          {b.title}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              </Field>
            </div>

            {draft.kind === "lark" ? (
              <>
                <div className="grid grid-cols-2 gap-3">
                  <Field label="App ID" htmlFor="conn-app-id">
                    <Input id="conn-app-id" value={draft.larkAppId} onChange={(e) => set("larkAppId", e.target.value)} placeholder="cli_a1b2c3…" className="font-mono" autoComplete="off" />
                  </Field>
                  <Field label="Domain" htmlFor="conn-domain">
                    <Select value={draft.larkDomain} onValueChange={(v) => v && set("larkDomain", v as LarkDomain)}>
                      <SelectTrigger id="conn-domain" className="w-full">
                        <SelectValue>{draft.larkDomain === "lark" ? "Lark (larksuite.com)" : "Feishu (feishu.cn)"}</SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="feishu">Feishu (feishu.cn)</SelectItem>
                        <SelectItem value="lark">Lark (larksuite.com)</SelectItem>
                      </SelectContent>
                    </Select>
                  </Field>
                </div>
                <Field label="App Secret" htmlFor="conn-secret">
                  <Input
                    id="conn-secret"
                    type="password"
                    value={draft.larkAppSecret}
                    onChange={(e) => set("larkAppSecret", e.target.value)}
                    placeholder={editing ? "Unchanged (stored)" : "App secret"}
                    className="font-mono"
                    autoComplete="new-password"
                  />
                </Field>
                <Field
                  label="Allowed users"
                  htmlFor="conn-users"
                  hint="One per line: open_id (ou_…) or email. Everyone else is ignored; the bot runs commands on this machine."
                >
                  <Textarea id="conn-users" value={draft.larkAllowedUsers} onChange={(e) => set("larkAllowedUsers", e.target.value)} placeholder={"ou_xxxxxxxx\nyou@company.com"} className="font-mono text-caption" rows={3} />
                </Field>
              </>
            ) : (
              <>
                <Field label="Repositories" htmlFor="conn-repos" hint="One owner/repo per line.">
                  <Textarea id="conn-repos" value={draft.githubRepos} onChange={(e) => set("githubRepos", e.target.value)} placeholder="acme/app" className="font-mono text-caption" rows={3} />
                </Field>
                <div className="grid grid-cols-2 gap-3">
                  <Field label="Trigger word" htmlFor="conn-trigger">
                    <Input id="conn-trigger" value={draft.githubTriggerWord} onChange={(e) => set("githubTriggerWord", e.target.value)} placeholder="@ton618" className="font-mono" />
                  </Field>
                  <Field label="Allowed logins" htmlFor="conn-logins" hint={ghLogin ? `gh: ${ghLogin}` : undefined}>
                    <Input id="conn-logins" value={draft.githubAllowedLogins} onChange={(e) => set("githubAllowedLogins", e.target.value)} placeholder="your-login" className="font-mono" />
                  </Field>
                </div>
              </>
            )}

            <label className="flex items-center justify-between gap-3 text-label">
              <span>Enabled</span>
              <Switch checked={draft.enabled} onCheckedChange={(v) => set("enabled", Boolean(v))} />
            </label>
          </div>

          <DialogFooter>
            <Button type="button" variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={pending}>
              {pending ? "Saving…" : editing ? "Save" : "Add connector"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Field({ label, htmlFor, hint, children }: { label: string; htmlFor: string; hint?: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={htmlFor}>{label}</Label>
      {children}
      {hint && <p className="text-micro text-muted-foreground-2">{hint}</p>}
    </div>
  );
}
