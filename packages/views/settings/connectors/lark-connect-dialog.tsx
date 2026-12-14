import * as React from "react";
import { Check, ChevronRight, ExternalLink, MessageCircle, Plus } from "lucide-react";
import {
  useCaptains,
  useConnectors,
  useCreateConnector,
  type CaptainCard,
  type LarkDomain,
} from "@ton618/core";
import {
  Button,
  buttonVariants,
  cn,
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
  Textarea,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../../captains/captain-avatar";
import { openNewCaptainDialog } from "../../captains/captain-dialog-store";
import { openCaptainSettings } from "../../captains/captain-settings-store";
import {
  draftToCreateInput,
  emptyDraft,
  validateDraft,
  type ConnectorDraft,
} from "./connector-form";
import {
  LARK_MESSAGE_EVENT,
  LARK_REQUIRED_SCOPES,
  larkBotChatUrl,
  larkConsoleAppsUrl,
  larkConsoleUrl,
  larkRegionLabel,
} from "./lark-integration-model";
import { LarkQrScan, useLarkQrSetup } from "./lark-qr-setup";
import { RegionPicker } from "./lark-region-picker";

type Step = "captain" | "setup" | "scan" | "done" | "manual";

/**
 * Connect a captain to Feishu/Lark. From Settings › Integrations it FIRST asks which captain the
 * bot binds to (a picker with avatars, or "Create a new captain"), so it never creates an unbound
 * bot; from a captain's own settings that captain is fixed. Then pick the cloud, scan the QR
 * (Feishu creates a bot the user owns), and finish on "Connected: <bot>" with Open chat / Done.
 * "Use an existing app" keeps the manual App ID / App Secret path.
 */
export function LarkConnectDialog({
  onClose,
  botId: fixedBotId,
  startManual = false,
}: {
  onClose: () => void;
  /** Opened for one captain: it answers, so the picker is skipped. */
  botId?: string;
  /** Open straight on the manual (existing app) form. */
  startManual?: boolean;
}): React.JSX.Element {
  const captainsQuery = useCaptains();
  const bots = React.useMemo(() => (captainsQuery.data ?? []).filter((b) => !b.archived), [captainsQuery.data]);
  const connectorsQuery = useConnectors();
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [botId, setBotId] = React.useState(fixedBotId ?? "");
  const [step, setStep] = React.useState<Step>(startManual ? "manual" : fixedBotId ? "setup" : "captain");
  const setup = useLarkQrSetup();
  const session = setup.session;

  // With a single captain there is nothing to choose: preselect it (Continue still confirms).
  const onlyBotId = bots.length === 1 ? bots[0]?.id : undefined;
  React.useEffect(() => {
    if (onlyBotId) setBotId((b) => b || onlyBotId);
  }, [onlyBotId]);

  // Completion moves on to the result at once.
  React.useEffect(() => {
    if (step === "scan" && setup.phase === "success") setStep("done");
  }, [step, setup.phase]);

  const startScan = () => {
    if (!botId) {
      toast.error("Pick the captain that answers these chats.");
      return;
    }
    setStep("scan");
    setup.start({ region, botId });
  };

  const close = () => onClose();
  const selectedBot = bots.find((b) => b.id === botId);
  const cloud = larkRegionLabel(region);
  const connectedByBot = React.useMemo(() => {
    const out = new Map<string, number>();
    for (const c of connectorsQuery.data ?? []) {
      if (c.kind === "lark") out.set(c.botId, (out.get(c.botId) ?? 0) + 1);
    }
    return out;
  }, [connectorsQuery.data]);

  const title =
    step === "manual"
      ? `Connect an existing ${cloud} app`
      : step === "captain"
        ? "Which captain answers?"
        : step === "done"
          ? "Bot connected"
          : `Create a ${cloud} bot`;
  const description =
    step === "manual"
      ? "Use a custom app you already created in the developer console."
      : step === "captain"
        ? "The new Feishu / Lark bot binds to one captain. Its DMs and group @-mentions reach that captain."
        : step === "done"
          ? `Messages to this bot now reach ${selectedBot?.title ?? "your captain"}.`
          : `Scan a code in ${cloud} and it creates a bot for ${selectedBot?.title ?? "your captain"}. No App ID or secret to copy.`;

  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>

        {step === "captain" && (
          <CaptainPicker
            bots={bots}
            loading={captainsQuery.isLoading}
            value={botId}
            onChange={setBotId}
            connectedByBot={connectedByBot}
            onCreate={() => {
              close();
              openNewCaptainDialog();
            }}
          />
        )}

        {step === "setup" && (
          <div className="flex flex-col gap-4">
            {selectedBot && <SelectedCaptain bot={selectedBot} onChange={fixedBotId ? undefined : () => setStep("captain")} />}
            <div className="flex flex-col gap-1.5">
              <Label>Where is your team?</Label>
              <RegionPicker value={region} onChange={setRegion} />
            </div>
          </div>
        )}

        {step === "scan" && <LarkQrScan region={region} setup={setup} onRetry={startScan} />}

        {step === "done" && session && (
          <LarkConnectedResult
            botName={session.botName || session.connector?.name || "your bot"}
            region={session.region}
            appId={session.appId ?? session.connector?.lark?.appId ?? ""}
            consoleUrl={session.consoleUrl}
          />
        )}

        {step === "manual" && (
          <ManualStep region={region} onRegion={setRegion} botId={botId} onBot={setBotId} bots={bots} loadingBots={captainsQuery.isLoading} onDone={close} />
        )}

        {step !== "manual" && (
          <DialogFooter className="items-center sm:justify-between">
            {step === "setup" || step === "captain" ? (
              <button
                type="button"
                className="text-caption text-muted-foreground-2 underline-offset-4 hover:text-foreground hover:underline"
                onClick={() => setStep("manual")}
              >
                Advanced: connect an existing app
              </button>
            ) : (
              <span />
            )}
            <div className="flex items-center gap-2">
              {step === "captain" && (
                <>
                  <Button type="button" variant="ghost" onClick={close}>
                    Cancel
                  </Button>
                  <Button type="button" onClick={() => setStep("setup")} disabled={!botId}>
                    <span>Continue</span>
                    <ChevronRight className="size-3.5" />
                  </Button>
                </>
              )}
              {step === "setup" && (
                <>
                  <Button type="button" variant="ghost" onClick={() => (fixedBotId ? close() : setStep("captain"))}>
                    {fixedBotId ? "Cancel" : "Back"}
                  </Button>
                  <Button type="button" onClick={startScan} disabled={!botId}>
                    <span>Show QR code</span>
                    <ChevronRight className="size-3.5" />
                  </Button>
                </>
              )}
              {step === "scan" && (
                <>
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={() => {
                      setup.stop();
                      setStep("setup");
                    }}
                  >
                    Back
                  </Button>
                  <Button type="button" variant="outline" onClick={close}>
                    Close
                  </Button>
                </>
              )}
              {step === "done" && (
                <>
                  {botId && (
                    <Button
                      type="button"
                      variant="ghost"
                      onClick={() => {
                        close();
                        openCaptainSettings(botId, "lark");
                      }}
                    >
                      Captain settings
                    </Button>
                  )}
                  <Button type="button" onClick={close}>
                    Done
                  </Button>
                </>
              )}
            </div>
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** "Connected: <bot>" with Open chat and Manage in Feishu. */
export function LarkConnectedResult({
  botName,
  region,
  appId,
  consoleUrl,
}: {
  botName: string;
  region: LarkDomain;
  appId: string;
  consoleUrl?: string;
}): React.JSX.Element {
  const cloud = larkRegionLabel(region);
  return (
    <div data-slot="lark-connected" className="flex flex-col gap-4">
      <div className="flex items-center gap-3 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-3 shadow-card">
        <span className="grid size-8 shrink-0 place-items-center rounded-md bg-foreground text-background">
          <Check className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-label font-medium text-foreground">Connected: {botName}</span>
          <span className="text-micro text-muted-foreground-2">
            DM it, or @-mention it in a group. It replies in the chat.
          </span>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {appId && (
          <a href={larkBotChatUrl(region, appId)} target="_blank" rel="noreferrer" className={buttonVariants({ variant: "default", size: "sm" })}>
            <MessageCircle className="size-3.5" />
            Open chat
          </a>
        )}
        {appId && (
          <a
            href={consoleUrl || larkConsoleUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className={buttonVariants({ variant: "outline", size: "sm" })}
          >
            Manage in {cloud}
            <ExternalLink className="size-3.5" />
          </a>
        )}
      </div>
      <p className="text-micro text-muted-foreground-2">
        You are already linked. A teammate&apos;s first message gets a one-time link to sign in to ton618; people outside this
        workspace are turned away. Send /help to the bot for its commands, such as /issue.
      </p>
    </div>
  );
}

function SelectedCaptain({ bot, onChange }: { bot: CaptainCard; onChange?: () => void }): React.JSX.Element {
  return (
    <div className="flex items-center gap-2.5 rounded-lg border-[0.5px] border-border-2 px-3 py-2">
      <CaptainAvatar avatar={bot.captainAvatar} name={bot.title} seed={bot.id} size={28} />
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="text-micro text-muted-foreground-2">Answers as</span>
        <span className="truncate text-label font-medium text-foreground">{bot.title}</span>
      </div>
      {onChange && (
        <Button type="button" size="xs" variant="ghost" onClick={onChange}>
          Change
        </Button>
      )}
    </div>
  );
}

/** Captain picker with avatars; "Create a new captain" closes the dialog and opens that flow. */
export function CaptainPicker({
  bots,
  loading,
  value,
  onChange,
  connectedByBot,
  onCreate,
}: {
  bots: readonly CaptainCard[];
  loading: boolean;
  value: string;
  onChange: (id: string) => void;
  connectedByBot: ReadonlyMap<string, number>;
  onCreate: () => void;
}): React.JSX.Element {
  if (loading) {
    return (
      <div className="flex flex-col gap-1.5" aria-hidden="true">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-[52px] w-full rounded-lg" />
        ))}
      </div>
    );
  }
  return (
    <div role="radiogroup" aria-label="Captain" className="flex max-h-[320px] flex-col gap-1.5 overflow-y-auto">
      {bots.map((b) => {
        const active = value === b.id;
        const n = connectedByBot.get(b.id) ?? 0;
        return (
          <button
            key={b.id}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => onChange(b.id)}
            className={cn(
              "flex items-center gap-2.5 rounded-lg border-[0.5px] px-3 py-2 text-left transition-colors",
              active ? "border-foreground/60 bg-secondary" : "border-border-2 hover:bg-secondary/60",
            )}
          >
            <CaptainAvatar avatar={b.captainAvatar} name={b.title} seed={b.id} size={32} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-label font-medium text-foreground">{b.title}</span>
              <span className="truncate text-micro text-muted-foreground-2">
                {n > 0 ? `${n} Lark bot${n === 1 ? "" : "s"} connected` : b.captainDescription || "No Lark bot yet"}
              </span>
            </span>
            <span
              aria-hidden="true"
              className={cn(
                "grid size-3.5 shrink-0 place-items-center rounded-full border-[0.5px]",
                active ? "border-foreground bg-foreground" : "border-border-3",
              )}
            >
              {active && <span className="size-1.5 rounded-full bg-background" />}
            </span>
          </button>
        );
      })}
      <button
        type="button"
        onClick={onCreate}
        className="flex items-center gap-2.5 rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-2 text-left text-muted-foreground-1 transition-colors hover:bg-secondary/60 hover:text-foreground"
      >
        <span className="grid size-8 place-items-center rounded-lg border-[0.5px] border-border-2">
          <Plus className="size-3.5" />
        </span>
        <span className="flex flex-col">
          <span className="text-label font-medium">Create a new captain</span>
          <span className="text-micro text-muted-foreground-2">Then connect it from its settings › Lark</span>
        </span>
      </button>
    </div>
  );
}

function BotSelect({
  id,
  botId,
  onBot,
  bots,
  loading,
  selectedTitle,
}: {
  id: string;
  botId: string;
  onBot: (id: string) => void;
  bots: readonly { id: string; title: string }[];
  loading: boolean;
  selectedTitle?: string;
}): React.JSX.Element {
  if (loading) return <Skeleton className="h-[var(--button-height-default)] w-full" />;
  return (
    <Select value={botId || null} onValueChange={(v) => v && onBot(String(v))}>
      <SelectTrigger id={id} className="w-full">
        <SelectValue>{selectedTitle ?? (bots.length === 0 ? "No bots yet: create one in Fleet" : "Pick a bot")}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        {bots.map((b) => (
          <SelectItem key={b.id} value={b.id}>
            {b.title}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function ChecklistItem({ n, children }: { n: number; children: React.ReactNode }): React.JSX.Element {
  return (
    <li className="flex gap-2.5">
      <span className="mt-px grid size-4 shrink-0 place-items-center rounded-full border-[0.5px] border-border-3 font-mono text-[10px] tabular-nums text-muted-foreground-2">
        {n}
      </span>
      <span className="leading-relaxed">{children}</span>
    </li>
  );
}

// ---------------------------------------------------------------- Advanced: manual

function ManualStep({
  region,
  onRegion,
  botId,
  onBot,
  bots,
  loadingBots,
  onDone,
}: {
  region: LarkDomain;
  onRegion: (r: LarkDomain) => void;
  botId: string;
  onBot: (id: string) => void;
  bots: readonly { id: string; title: string }[];
  loadingBots: boolean;
  onDone: () => void;
}): React.JSX.Element {
  const create = useCreateConnector();
  const [draft, setDraft] = React.useState<ConnectorDraft>(() => ({ ...emptyDraft("lark", botId), larkDomain: region }));
  const set = <K extends keyof ConnectorDraft>(key: K, value: ConnectorDraft[K]) => setDraft((d) => ({ ...d, [key]: value }));
  React.useEffect(() => setDraft((d) => ({ ...d, larkDomain: region })), [region]);
  React.useEffect(() => setDraft((d) => ({ ...d, botId })), [botId]);
  const cloud = larkRegionLabel(region);
  const selectedBot = bots.find((b) => b.id === botId);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const problem = validateDraft(draft, false);
    if (problem) {
      toast.error(problem);
      return;
    }
    create.mutate(draftToCreateInput(draft), {
      onSuccess: () => {
        toast.success(`Connected ${cloud} app ${draft.larkAppId.trim()}`);
        onDone();
      },
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <ol className="flex flex-col gap-2 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-2.5 text-caption text-muted-foreground-1 shadow-card">
        <ChecklistItem n={1}>
          Create a custom app at{" "}
          <a href={larkConsoleAppsUrl(region)} target="_blank" rel="noreferrer" className="text-foreground underline-offset-4 hover:underline">
            {larkConsoleAppsUrl(region).replace("https://", "")}
          </a>
          .
        </ChecklistItem>
        <ChecklistItem n={2}>Add the Bot capability.</ChecklistItem>
        <ChecklistItem n={3}>
          Permissions: <code className="font-mono text-micro text-foreground">{LARK_REQUIRED_SCOPES.join(", ")}</code>.
        </ChecklistItem>
        <ChecklistItem n={4}>
          Events: subscribe <code className="font-mono text-micro text-foreground">{LARK_MESSAGE_EVENT}</code> with{" "}
          <span className="text-foreground">long connection</span> delivery (no public URL needed).
        </ChecklistItem>
        <ChecklistItem n={5}>Publish a version, then copy the App ID and App Secret from Credentials.</ChecklistItem>
      </ol>

      <div className="grid grid-cols-2 gap-3">
        <div className="flex min-w-0 flex-col gap-1.5">
          <Label>Cloud</Label>
          <Select value={region} onValueChange={(v) => v && onRegion(v as LarkDomain)}>
            <SelectTrigger className="w-full">
              <SelectValue>{region === "lark" ? "Lark" : "Feishu 飞书"}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="feishu">Feishu 飞书</SelectItem>
              <SelectItem value="lark">Lark</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <Label htmlFor="manual-bot">Bot that answers</Label>
          <BotSelect id="manual-bot" botId={botId} onBot={onBot} bots={bots} loading={loadingBots} selectedTitle={selectedBot?.title} />
        </div>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div className="flex min-w-0 flex-col gap-1.5">
          <Label htmlFor="manual-app-id">App ID</Label>
          <Input id="manual-app-id" value={draft.larkAppId} onChange={(e) => set("larkAppId", e.target.value)} placeholder="cli_a1b2c3…" className="font-mono" autoComplete="off" />
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <Label htmlFor="manual-secret">App Secret</Label>
          <Input id="manual-secret" type="password" value={draft.larkAppSecret} onChange={(e) => set("larkAppSecret", e.target.value)} placeholder="App secret" className="font-mono" autoComplete="new-password" />
        </div>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="manual-users">Allowed without linking (optional)</Label>
        <Textarea id="manual-users" rows={2} value={draft.larkAllowedUsers} onChange={(e) => set("larkAllowedUsers", e.target.value)} className="font-mono text-caption" placeholder={"ou_xxxxxxxx\nyou@company.com"} />
        <p className="text-micro text-muted-foreground-2">
          One open_id (ou_…) or email per line; they talk to the bot as you. Everyone else links their own ton618 account on their first message.
        </p>
      </div>
      <DialogFooter>
        <Button type="button" variant="ghost" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={create.isPending}>
          <MessageCircle className="size-3.5" />
          {create.isPending ? "Connecting…" : "Connect app"}
        </Button>
      </DialogFooter>
    </form>
  );
}
