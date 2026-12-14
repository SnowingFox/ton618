import * as React from "react";
import {
  useCaptains,
  useCreateConnector,
  useGitHubStatus,
  useUpdateConnector,
  type Connector,
  type ConnectorKind,
  type LarkDomain,
} from "@ton618/core";
import {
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
  Skeleton,
  Switch,
  Textarea,
  toast,
} from "@ton618/ui";
import {
  draftFromConnector,
  draftToCreateInput,
  draftToUpdateInput,
  emptyDraft,
  validateDraft,
  type ConnectorDraft,
} from "./connector-form";

export type ConnectorDialogState =
  | { mode: "create"; kind: ConnectorKind }
  | { mode: "edit"; connector: Connector }
  | null;

/** Create a GitHub connector, or edit any connector (Lark creation goes through LarkConnectDialog). */
export function ConnectorDialog({
  state,
  onClose,
}: {
  state: NonNullable<ConnectorDialogState>;
  onClose: () => void;
}): React.JSX.Element {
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
  const kindLabel = draft.kind === "lark" ? (draft.larkDomain === "lark" ? "Lark" : "Feishu") : "GitHub";
  const createdByQR = state.mode === "edit" && state.connector.lark?.createdVia === "qr";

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
      <DialogContent className="sm:max-w-lg flat-overlay">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>
              {draft.kind === "github"
                ? editing
                  ? "Edit GitHub trigger"
                  : "Add GitHub issue & PR trigger"
                : `Edit ${kindLabel} bot`}
            </DialogTitle>
            <DialogDescription>
              {draft.kind === "lark"
                ? createdByQR
                  ? `Created by QR setup in ${kindLabel}. The credentials are managed for you.`
                  : "A custom app with the Bot capability and long-connection event delivery."
                : "Uses this machine's `gh` login to read and comment."}
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-3">
            <div className="grid grid-cols-2 gap-3">
              <Field label="Name" htmlFor="conn-name">
                <Input id="conn-name" value={draft.name} onChange={(e) => set("name", e.target.value)} placeholder={kindLabel} />
              </Field>
              <Field label="Bot that answers" htmlFor="conn-bot">
                {captainsQuery.isLoading ? (
                  <Skeleton className="h-[var(--button-height-default)] w-full" />
                ) : (
                  <Select value={draft.botId || null} onValueChange={(v) => v && set("botId", String(v))}>
                    <SelectTrigger id="conn-bot" className="w-full">
                      <SelectValue>{selectedBot?.title ?? (bots.length === 0 ? "No bots yet" : "Pick a bot")}</SelectValue>
                    </SelectTrigger>
                    <SelectContent className="flat-overlay">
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
                {!createdByQR && (
                  <>
                    <div className="grid grid-cols-2 gap-3">
                      <Field label="App ID" htmlFor="conn-app-id">
                        <Input id="conn-app-id" value={draft.larkAppId} onChange={(e) => set("larkAppId", e.target.value)} placeholder="cli_a1b2c3…" className="font-mono" autoComplete="off" />
                      </Field>
                      <Field label="Cloud" htmlFor="conn-domain">
                        <Select value={draft.larkDomain} onValueChange={(v) => v && set("larkDomain", v as LarkDomain)}>
                          <SelectTrigger id="conn-domain" className="w-full">
                            <SelectValue>{draft.larkDomain === "lark" ? "Lark (larksuite.com)" : "Feishu (feishu.cn)"}</SelectValue>
                          </SelectTrigger>
                          <SelectContent className="flat-overlay">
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
                        placeholder="Unchanged (stored)"
                        className="font-mono"
                        autoComplete="new-password"
                      />
                    </Field>
                  </>
                )}
                <Field
                  label="Who can talk to the bot"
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
              {pending ? "Saving…" : editing ? "Save" : "Add trigger"}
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
