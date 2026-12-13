import * as React from "react";
import { QRCode } from "react-qr-code";
import {
  Check,
  ChevronRight,
  Copy,
  ExternalLink,
  MessageCircle,
  RefreshCw,
  Smartphone,
  TriangleAlert,
} from "lucide-react";
import {
  Ton618ApiError,
  useBeginLarkRegistration,
  useCaptains,
  useCancelLarkRegistration,
  useConnectors,
  useCreateConnector,
  useLarkRegistration,
  type Connector,
  type LarkDomain,
  type LarkRegistrationSession,
} from "@ton618/core";
import {
  Button,
  buttonVariants,
  cn,
  copyText,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  DurationRoll,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  Textarea,
  TextShimmer,
  toast,
} from "@ton618/ui";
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
  larkConnectionPhase,
  larkConnectionView,
  registrationErrorView,
  remainingMs,
} from "./lark-integration-model";
import { StatusDot } from "../settings-page-header";

type Step = "setup" | "scan" | "done" | "manual";

const QR_SIZE = 184;

/**
 * Guided Feishu/Lark bot setup: pick the cloud and the ton618 bot, scan a QR code in Feishu
 * (Feishu creates a bot the user owns, the server stores its credentials as a connector), then
 * finish with a short checklist and the allowed-users list. "Connect an existing app" keeps the
 * manual App ID / App Secret path.
 */
export function LarkConnectDialog({
  onClose,
  botId: fixedBotId,
}: {
  onClose: () => void;
  /** Opened from a bot's Messaging section: that bot answers, so the picker is hidden. */
  botId?: string;
}): React.JSX.Element {
  const captainsQuery = useCaptains();
  const bots = React.useMemo(
    () => (captainsQuery.data ?? []).filter((b) => !b.archived),
    [captainsQuery.data],
  );
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [botId, setBotId] = React.useState(fixedBotId ?? "");
  const [step, setStep] = React.useState<Step>("setup");
  const [sessionId, setSessionId] = React.useState<string>();
  const begin = useBeginLarkRegistration();
  const cancel = useCancelLarkRegistration();
  const sessionQuery = useLarkRegistration(sessionId);
  const session = sessionQuery.data;
  const lost = sessionQuery.error instanceof Ton618ApiError && sessionQuery.error.status === 404;

  const onlyBotId = bots.length === 1 ? bots[0]?.id : undefined;
  React.useEffect(() => {
    if (onlyBotId) setBotId((b) => b || onlyBotId);
  }, [onlyBotId]);

  // Success moves on to the checklist.
  React.useEffect(() => {
    if (step === "scan" && session?.status === "success") setStep("done");
  }, [step, session?.status]);

  // Closing (or leaving the scan step) stops a pending session on the server.
  const pendingRef = React.useRef<string | undefined>(undefined);
  pendingRef.current = session?.status === "pending" ? session.sessionId : undefined;
  const cancelMutate = cancel.mutate;
  React.useEffect(
    () => () => {
      if (pendingRef.current) cancelMutate(pendingRef.current);
    },
    [cancelMutate],
  );

  const startScan = () => {
    if (!botId) {
      toast.error("Pick the bot that answers these chats.");
      return;
    }
    if (pendingRef.current) cancelMutate(pendingRef.current);
    setSessionId(undefined);
    setStep("scan");
    begin.mutate(
      { region, botId },
      {
        onSuccess: (s) => setSessionId(s.sessionId),
        onError: () => undefined,
      },
    );
  };

  const close = () => onClose();
  const selectedBot = bots.find((b) => b.id === botId);

  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>
            {step === "manual"
              ? `Connect an existing ${larkRegionLabel(region)} app`
              : step === "done"
                ? "Bot connected"
                : `Create a ${larkRegionLabel(region)} bot`}
          </DialogTitle>
          <DialogDescription>
            {step === "manual"
              ? "Use a custom app you already created in the developer console."
              : step === "done"
                ? "Messages to this bot now reach your ton618 bot."
                : `Scan a code in ${larkRegionLabel(region)} and it creates a bot for you. No App ID or secret to copy.`}
          </DialogDescription>
        </DialogHeader>

        {step === "setup" && (
          <SetupStep
            region={region}
            onRegion={setRegion}
            botId={botId}
            onBot={setBotId}
            bots={bots}
            loadingBots={captainsQuery.isLoading}
            selectedTitle={selectedBot?.title}
            fixedBot={Boolean(fixedBotId)}
          />
        )}

        {step === "scan" && (
          <ScanStep
            region={region}
            session={session}
            beginError={begin.error}
            lost={lost}
            onRetry={startScan}
          />
        )}

        {step === "done" && session && <DoneStep session={session} />}

        {step === "manual" && (
          <ManualStep region={region} onRegion={setRegion} botId={botId} onBot={setBotId} bots={bots} loadingBots={captainsQuery.isLoading} onDone={close} />
        )}

        {step !== "manual" && (
          <DialogFooter className="items-center sm:justify-between">
            {step === "setup" ? (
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
              {step === "setup" && (
                <>
                  <Button type="button" variant="ghost" onClick={close}>
                    Cancel
                  </Button>
                  <Button type="button" onClick={startScan} disabled={!botId}>
                    <span>Continue</span>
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
                      if (pendingRef.current) cancelMutate(pendingRef.current);
                      setSessionId(undefined);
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
                <Button type="button" onClick={close}>
                  Done
                </Button>
              )}
            </div>
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------- Step 1

function SetupStep({
  region,
  onRegion,
  botId,
  onBot,
  bots,
  loadingBots,
  selectedTitle,
  fixedBot = false,
}: {
  region: LarkDomain;
  onRegion: (r: LarkDomain) => void;
  botId: string;
  onBot: (id: string) => void;
  bots: readonly { id: string; title: string }[];
  loadingBots: boolean;
  selectedTitle?: string;
  fixedBot?: boolean;
}): React.JSX.Element {
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label>Where is your team?</Label>
        <RegionPicker value={region} onChange={onRegion} />
      </div>
      {fixedBot ? (
        <p className="text-micro text-muted-foreground-2">
          Direct messages and group @-mentions go to {selectedTitle ? <span className="text-foreground">{selectedTitle}</span> : "this bot"}. It replies in the same chat.
        </p>
      ) : (
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="lark-bot">Bot that answers</Label>
        <BotSelect id="lark-bot" botId={botId} onBot={onBot} bots={bots} loading={loadingBots} selectedTitle={selectedTitle} />
        <p className="text-micro text-muted-foreground-2">
          Direct messages and group @-mentions go to this bot&apos;s thread. It replies in the same chat.
        </p>
      </div>
      )}
    </div>
  );
}

function RegionPicker({ value, onChange }: { value: LarkDomain; onChange: (r: LarkDomain) => void }): React.JSX.Element {
  const options: { id: LarkDomain; title: string; hint: string }[] = [
    { id: "feishu", title: "Feishu 飞书", hint: "feishu.cn" },
    { id: "lark", title: "Lark", hint: "larksuite.com" },
  ];
  return (
    <div role="radiogroup" className="grid grid-cols-2 gap-2">
      {options.map((o) => {
        const active = value === o.id;
        return (
          <button
            key={o.id}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => onChange(o.id)}
            className={cn(
              "flex flex-col items-start gap-0.5 rounded-lg border-[0.5px] px-3 py-2.5 text-left transition-colors",
              active
                ? "border-foreground/60 bg-secondary text-foreground"
                : "border-border-2 text-muted-foreground-1 hover:bg-secondary/60",
            )}
          >
            <span className="flex w-full items-center justify-between text-label font-medium text-foreground">
              {o.title}
              <span
                aria-hidden="true"
                className={cn(
                  "grid size-3.5 place-items-center rounded-full border-[0.5px]",
                  active ? "border-foreground bg-foreground" : "border-border-3",
                )}
              >
                {active && <span className="size-1.5 rounded-full bg-background" />}
              </span>
            </span>
            <span className="font-mono text-micro text-muted-foreground-2">{o.hint}</span>
          </button>
        );
      })}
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

// ---------------------------------------------------------------- Step 2

function useNow(active: boolean): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [active]);
  return now;
}

function ScanStep({
  region,
  session,
  beginError,
  lost,
  onRetry,
}: {
  region: LarkDomain;
  session?: LarkRegistrationSession;
  beginError: Error | null;
  lost: boolean;
  onRetry: () => void;
}): React.JSX.Element {
  const cloud = larkRegionLabel(region);
  const pending = !beginError && !lost && (!session || session.status === "pending");
  const now = useNow(pending && Boolean(session));
  const left = remainingMs(session?.expiresAt, now);
  const failed = Boolean(beginError) || lost || session?.status === "error";
  const errorView = failed
    ? beginError
      ? { title: `Could not reach ${cloud}`, detail: beginError.message, retryLabel: "Retry" }
      : registrationErrorView(session, lost)
    : undefined;

  return (
    <div className="flex flex-col items-center gap-3">
      {/* Fixed footprint: QR plate, then two text lines, whatever the state. */}
      <div
        className="relative grid place-items-center rounded-xl border-[0.5px] border-card-hairline bg-white p-3 shadow-card"
        style={{ width: QR_SIZE + 24, height: QR_SIZE + 24 }}
      >
        {session?.qrUrl && !failed ? (
          <QRCode value={session.qrUrl} size={QR_SIZE} level="M" bgColor="#ffffff" fgColor="#0a0a0a" title={`Scan with ${cloud}`} />
        ) : failed ? (
          <div className="flex flex-col items-center gap-2 px-4 text-center text-neutral-700">
            <TriangleAlert className="size-5" />
            <span className="text-caption font-medium">{errorView?.title}</span>
          </div>
        ) : (
          <Skeleton className="size-full rounded-md" />
        )}
        {session?.qrUrl && !failed && left === 0 && (
          <div className="absolute inset-0 grid place-items-center rounded-xl bg-white/90 text-caption font-medium text-neutral-800">
            Expired
          </div>
        )}
      </div>

      {failed && errorView ? (
        <div className="flex min-h-[52px] w-full flex-col items-center gap-2 text-center">
          {errorView.detail && (
            <p className="line-clamp-2 max-w-[360px] break-words text-caption text-muted-foreground-2">{errorView.detail}</p>
          )}
          <Button type="button" size="sm" variant="outline" onClick={onRetry}>
            <RefreshCw className="size-3.5" />
            {errorView.retryLabel}
          </Button>
        </div>
      ) : (
        <div className="flex min-h-[52px] w-full flex-col items-center gap-1.5 text-center">
          <p className="flex items-center gap-1.5 text-caption text-muted-foreground-1">
            <Smartphone className="size-3.5 shrink-0" />
            Open {cloud} on your phone and scan to create your bot.
          </p>
          <div className="flex items-center gap-2 text-caption">
            <DotGridLoader size={11} label="Waiting for authorization" className="text-muted-foreground-2" />
            <TextShimmer tone="tertiary">Waiting for you to authorize in {cloud}…</TextShimmer>
            <span className="text-muted-foreground-3">·</span>
            <span className="text-muted-foreground-2">
              {session ? (
                <>
                  <DurationRoll ms={Math.max(left, 1000)} align="end" /> left
                </>
              ) : (
                <Skeleton className="inline-block h-3 w-14 align-middle" />
              )}
            </span>
          </div>
        </div>
      )}

      <div className="flex w-full items-center justify-center gap-2 border-t-[0.5px] border-border-1 pt-3">
        {session?.qrUrl && !failed ? (
          <>
            <a
              href={session.qrUrl}
              target="_blank"
              rel="noreferrer"
              className={buttonVariants({ variant: "outline", size: "xs" })}
            >
              <ExternalLink className="size-3" />
              Open in {cloud}
            </a>
            <CopyButton text={session.qrUrl} label="Copy link" />
          </>
        ) : (
          <>
            <Skeleton className="h-[var(--button-height-xs)] w-28" />
            <Skeleton className="h-[var(--button-height-xs)] w-20" />
          </>
        )}
      </div>
    </div>
  );
}

function CopyButton({ text, label }: { text: string; label: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  return (
    <Button
      type="button"
      size="xs"
      variant="ghost"
      onClick={() => {
        void copyText(text).then((ok) => {
          if (!ok) return;
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        });
      }}
    >
      {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
      {copied ? "Copied" : label}
    </Button>
  );
}

// ---------------------------------------------------------------- Step 3

function DoneStep({ session }: { session: LarkRegistrationSession }): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const region = session.region;
  const cloud = larkRegionLabel(region);
  // The live connector (status and first message arrive over connectors.updated events).
  const connector: Connector | undefined =
    (connectorsQuery.data ?? []).find((c) => c.id === session.connector?.id) ?? session.connector;
  const appId = session.appId ?? connector?.lark?.appId ?? "";
  const phase = connector ? larkConnectionPhase(connector) : "connecting";
  const view = larkConnectionView(phase);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center gap-3 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-2.5 shadow-card">
        <span className="grid size-8 shrink-0 place-items-center rounded-md bg-foreground text-background">
          <Check className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-label font-medium text-foreground">
            {session.botName || connector?.name || "Your bot"}
          </span>
          <span className="flex items-center gap-1.5 text-micro text-muted-foreground-2">
            {phase === "waiting" || phase === "connecting" ? (
              <DotGridLoader size={9} label={view.label} />
            ) : (
              <StatusDot tone={view.tone} />
            )}
            {phase === "waiting" ? <TextShimmer tone="tertiary">{view.label}</TextShimmer> : view.label}
          </span>
        </div>
        {appId && (
          <a
            href={session.consoleUrl || larkConsoleUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className={buttonVariants({ variant: "ghost", size: "xs" })}
          >
            Manage in {cloud}
            <ExternalLink className="size-3" />
          </a>
        )}
      </div>

      <ol className="flex flex-col gap-2 text-caption text-muted-foreground-1">
        <ChecklistItem n={1}>
          Send the bot a message in {cloud}. This dialog switches to Connected when it arrives.{" "}
          {appId && (
            <a href={larkBotChatUrl(region, appId)} target="_blank" rel="noreferrer" className="text-foreground underline-offset-4 hover:underline">
              Open the chat
            </a>
          )}
        </ChecklistItem>
        <ChecklistItem n={2}>
          You are already linked. A teammate&apos;s first message gets a one-time link to sign in to ton618; people outside this workspace are turned away.
        </ChecklistItem>
        <ChecklistItem n={3}>In groups, add the bot and @-mention it. Send /help to the bot for its commands, such as /issue.</ChecklistItem>
      </ol>
      {phase === "error" && connector?.lastError && (
        <p className="line-clamp-3 rounded-md border-[0.5px] border-destructive/40 px-2.5 py-2 text-micro text-destructive">
          {connector.lastError}
        </p>
      )}
    </div>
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
