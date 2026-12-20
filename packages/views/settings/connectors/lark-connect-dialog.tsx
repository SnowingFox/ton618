import * as React from "react";
import { ArrowLeft, MessageSquare, Plus } from "lucide-react";
import {
  useCaptains,
  useConnectors,
  useCreateConnector,
  type CaptainCard,
  type Connector,
  type LarkDomain,
} from "@ton618/core";
import {
  Pressable, Button,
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
  OptionCard,
  SegmentedControl,
  SegmentedControlItem,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SelectionIndicator,
  Skeleton,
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
  captainLarkSummary,
  larkBotChatUrl,
  larkConsoleAppsUrl,
  larkRegionLabel,
} from "./lark-integration-model";
import { LarkQrScan, SuccessCheck, useLarkQrSetup } from "./lark-qr-setup";

type Step = "pick" | "scan" | "done" | "manual";

/**
 * Connect a captain to Feishu/Lark, in one dialog:
 *   1. pick the captain that answers (preselected when there is one) and the region;
 *   2. scan the QR (Feishu creates a bot the user owns, bound to that captain);
 *   then a short success moment whose "Done" lands on the captain's Lark pane.
 * Expired / cancelled / failed codes stay on step 2 with one line and "Try again". "Use an
 * existing app" keeps the manual App ID / App Secret path.
 */
export function LarkConnectDialog({
  onClose,
  botId: fixedBotId,
  startManual = false,
}: {
  onClose: () => void;
  /** A captain-specific setup keeps that captain in both connection flows. */
  botId?: string;
  /** Open straight on the manual (existing app) form. */
  startManual?: boolean;
}): React.JSX.Element {
  const captainsQuery = useCaptains();
  const bots = React.useMemo(() => (captainsQuery.data ?? []).filter((b) => !b.archived), [captainsQuery.data]);
  const connectorsQuery = useConnectors();
  const connectors = connectorsQuery.data ?? [];
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [botId, setBotId] = React.useState(fixedBotId ?? "");
  const [step, setStep] = React.useState<Step>(startManual ? "manual" : "pick");
  const setup = useLarkQrSetup();
  const session = setup.session;

  // With a single captain there is nothing to choose: preselect it.
  const onlyBotId = bots.length === 1 ? bots[0]?.id : undefined;
  React.useEffect(() => {
    if (onlyBotId) setBotId((b) => b || onlyBotId);
  }, [onlyBotId]);

  // Completion moves on to the result at once (the hook sees it on the next poll or push).
  React.useEffect(() => {
    if (step === "scan" && setup.phase === "success") setStep("done");
  }, [step, setup.phase]);

  const startScan = () => {
    if (!botId) return;
    setStep("scan");
    setup.start({ region, botId });
  };
  const selectedBot = bots.find((b) => b.id === botId);
  const captainName = selectedBot?.title ?? "your captain";
  const cloud = larkRegionLabel(session?.region ?? region);

  const finish = () => {
    onClose();
    if (botId) openCaptainSettings(botId, "integrations");
  };

  if (step === "manual") {
    return (
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent forceBackdrop className="flex flex-col gap-0 overflow-hidden p-0 sm:max-w-[480px] flat-overlay">
          <DialogHeader className="shrink-0 px-4 pt-4 pb-3">
            <DialogTitle className="pr-8">Use an existing {larkRegionLabel(region)} app</DialogTitle>
            <DialogDescription>For a custom app you already made in the developer console.</DialogDescription>
          </DialogHeader>
          <ManualStep
            region={region}
            onRegion={setRegion}
            botId={botId}
            onBot={fixedBotId ? undefined : setBotId}
            bots={bots}
            loadingBots={captainsQuery.isLoading}
            onDone={onClose}
            onBack={startManual ? undefined : () => setStep("pick")}
          />
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent forceBackdrop data-slot="lark-connect-dialog" data-step={step} className="gap-5 sm:max-w-[440px] flat-overlay">
        {step === "done" ? (
          <ConnectedMoment
            botName={session?.botName || session?.connector?.lark?.botName || session?.connector?.name || "Your bot"}
            captainName={captainName}
          />
        ) : (
          <DialogHeader className="gap-2.5">
            <StepIndicator current={step === "pick" ? 1 : 2} total={2} />
            <div className="flex flex-col gap-1">
              <DialogTitle>{step === "pick" ? (fixedBotId ? "Connect Lark / Feishu" : "Connect a bot") : `Scan with ${cloud}`}</DialogTitle>
              <DialogDescription className="text-caption text-muted-foreground-2">
                {step === "pick" ? (fixedBotId ? `Choose the region for ${captainName}.` : "Choose the captain that answers.") : `It creates a bot for ${captainName}.`}
              </DialogDescription>
            </div>
          </DialogHeader>
        )}

        {step === "pick" && (
          <div className="flex flex-col gap-4">
            {!fixedBotId && (
              <CaptainPicker
                bots={bots}
                loading={captainsQuery.isLoading}
                value={botId}
                onChange={setBotId}
                connectors={connectors}
                onCreate={() => {
                  onClose();
                  openNewCaptainDialog();
                }}
              />
            )}
            <div className="flex items-center justify-between gap-3">
              <span id="lark-region-label" className="text-caption text-muted-foreground-1">
                Region
              </span>
              <RegionSegmented value={region} onChange={setRegion} labelledBy="lark-region-label" />
            </div>
          </div>
        )}

        {step === "scan" && <LarkQrScan region={region} setup={setup} onRetry={startScan} className="py-1" />}

        <DialogFooter className="items-center sm:justify-between">
          {step === "pick" ? (
            <button
              type="button"
              className="-ml-1 rounded-md px-1 text-caption text-muted-foreground-2 underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring/25"
              onClick={() => setStep("manual")}
            >
              Use an existing app
            </button>
          ) : step === "scan" ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="-ml-2 text-muted-foreground-1"
              onClick={() => {
                setup.stop();
                setStep("pick");
              }}
            >
              <ArrowLeft className="size-3.5" />
              Back
            </Button>
          ) : (
            <span />
          )}
          <div className="flex items-center gap-2">
            {step === "pick" && (
              <Button variant="outline" type="button" size="sm" onClick={startScan} disabled={!botId}>
                Show QR code
              </Button>
            )}
            {step === "scan" && (
              <Button type="button" variant="ghost" size="sm" onClick={onClose}>
                Cancel
              </Button>
            )}
            {step === "done" && (
              <>
                <Button type="button" variant="ghost" size="sm" onClick={finish}>
                  Done
                </Button>
                <ChatLink
                  region={session?.region ?? region}
                  appId={session?.appId ?? session?.connector?.lark?.appId ?? ""}
                  onOpen={finish}
                />
              </>
            )}
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** "Step 1 of 2" as two short bars (the label is for screen readers). */
export function StepIndicator({ current, total }: { current: number; total: number }): React.JSX.Element {
  return (
    <div data-slot="step-indicator" className="flex items-center gap-1">
      <span className="sr-only">
        Step {current} of {total}
      </span>
      {Array.from({ length: total }, (_, i) => (
        <span
          key={i}
          aria-hidden="true"
          className={cn(
            "h-1 rounded-full transition-[width,background-color] duration-200",
            i + 1 === current ? "w-4 bg-foreground" : i + 1 < current ? "w-1.5 bg-foreground/45" : "w-1.5 bg-border-3",
          )}
        />
      ))}
    </div>
  );
}

/** Success: the check animates in, "<bot> is connected to <captain>". */
export function ConnectedMoment({ botName, captainName }: { botName: string; captainName: string }): React.JSX.Element {
  return (
    <div data-slot="lark-connected" className="flex flex-col items-center gap-3 px-2 pt-4 pb-1 text-center">
      <SuccessCheck size={52} />
      <div className="flex flex-col gap-1">
        <DialogTitle className="text-title-sm leading-snug">
          {botName} is connected to {captainName}
        </DialogTitle>
        <DialogDescription className="text-caption text-muted-foreground-2">DM it, or @mention it in a group.</DialogDescription>
      </div>
    </div>
  );
}

/** Primary "Open chat in Feishu" (an AppLink into the client). */
export function ChatLink({
  region,
  appId,
  onOpen,
  size = "sm",
}: {
  region: LarkDomain;
  appId: string;
  onOpen?: () => void;
  size?: "sm" | "xs";
}): React.JSX.Element | null {
  if (!appId) return null;
  return (
    <a
      href={larkBotChatUrl(region, appId)}
      target="_blank"
      rel="noreferrer"
      onClick={onOpen}
      className={buttonVariants({ variant: "outline", size })}
    >
      <MessageSquare className="size-3.5" />
      Open chat in {larkRegionLabel(region)}
    </a>
  );
}

/** Feishu (feishu.cn) or Lark (larksuite.com), as a compact segmented control. */
export function RegionSegmented({
  value,
  onChange,
  labelledBy,
  size = "sm",
}: {
  value: LarkDomain;
  onChange: (r: LarkDomain) => void;
  labelledBy?: string;
  size?: "sm" | "default";
}): React.JSX.Element {
  const options: { id: LarkDomain; label: string; hint: string }[] = [
    { id: "feishu", label: "Feishu 飞书", hint: "feishu.cn" },
    { id: "lark", label: "Lark", hint: "larksuite.com" },
  ];
  return (
    <SegmentedControl aria-labelledby={labelledBy} aria-label={labelledBy ? undefined : "Region"} onKeyDown={radioArrowKeys}>
      {options.map((o) => (
        <SegmentedControlItem
          key={o.id}
          size={size}
          active={value === o.id}
          title={o.hint}
          tabIndex={value === o.id ? 0 : -1}
          onClick={() => onChange(o.id)}
        >
          {o.label}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  );
}

/** Arrow keys move between the radios of a radiogroup and select (roving tabindex). */
function radioArrowKeys(e: React.KeyboardEvent<HTMLElement>): void {
  const keys = ["ArrowDown", "ArrowRight", "ArrowUp", "ArrowLeft"];
  if (!keys.includes(e.key)) return;
  const radios = Array.from(e.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]:not([disabled])'));
  const at = radios.indexOf(document.activeElement as HTMLElement);
  if (at < 0 || radios.length === 0) return;
  e.preventDefault();
  const step = e.key === "ArrowDown" || e.key === "ArrowRight" ? 1 : -1;
  const next = radios[(at + step + radios.length) % radios.length]!;
  next.focus();
  next.click();
}

/** Captain list with avatars and each captain's current Lark state; "New captain" inline. */
export function CaptainPicker({
  bots,
  loading,
  value,
  onChange,
  connectors,
  onCreate,
}: {
  bots: readonly CaptainCard[];
  loading: boolean;
  value: string;
  onChange: (id: string) => void;
  connectors: readonly Connector[];
  onCreate?: () => void;
}): React.JSX.Element {
  if (loading) {
    return (
      <div className="flex flex-col gap-1.5" aria-hidden="true">
        {[0, 1].map((i) => (
          <Skeleton key={i} className="h-[52px] w-full rounded-[var(--radius-card)]" />
        ))}
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-1.5">
      {bots.length > 0 && (
        <div role="radiogroup" aria-label="Captain" onKeyDown={radioArrowKeys} className="flex max-h-[264px] flex-col gap-1.5 overflow-y-auto p-px">
          {bots.map((b, i) => {
            const active = value === b.id;
            return (
              <OptionCard
                key={b.id}
                selected={active}
                tabIndex={active || (!value && i === 0) ? 0 : -1}
                onClick={() => onChange(b.id)}
                className="flex items-center gap-3 px-3 py-2.5"
              >
                <CaptainAvatar avatar={b.captainAvatar} name={b.title} seed={b.id} size={30} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-label font-medium text-foreground">{b.title}</span>
                  <span className="truncate text-micro text-muted-foreground-2">{captainLarkSummary(connectors, b.id)}</span>
                </span>
                <SelectionIndicator checked={active} />
              </OptionCard>
            );
          })}
        </div>
      )}
      {onCreate && (
        <Pressable
          type="button"
          onClick={onCreate}
          className="flex items-center gap-3 rounded-[var(--radius-card)] px-3 py-2 text-left text-muted-foreground-1 transition-colors outline-none hover:bg-secondary/50 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/30"
        >
          <span className="grid size-[30px] place-items-center rounded-md border-[0.5px] border-dashed border-border-3">
            <Plus className="size-3.5" />
          </span>
          <span className="text-label font-medium">New captain</span>
        </Pressable>
      )}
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
        <SelectValue>{selectedTitle ?? (bots.length === 0 ? "No captains yet" : "Pick a captain")}</SelectValue>
      </SelectTrigger>
      <SelectContent className="flat-overlay">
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
    <li className="flex min-w-0 gap-2.5">
      <span className="mt-px grid size-4 shrink-0 place-items-center rounded-full border-[0.5px] border-border-3 font-mono text-[10px] tabular-nums text-muted-foreground-2">
        {n}
      </span>
      <span className="min-w-0 leading-relaxed break-words">{children}</span>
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
  onBack,
}: {
  region: LarkDomain;
  onRegion: (r: LarkDomain) => void;
  botId: string;
  onBot?: (id: string) => void;
  bots: readonly { id: string; title: string }[];
  loadingBots: boolean;
  onDone: () => void;
  /** Back to the QR flow (absent when the dialog opened straight on this form). */
  onBack?: () => void;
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
    <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col">
      <div
        data-slot="dialog-body"
        className="flex min-h-0 flex-1 flex-col gap-4 overflow-x-hidden overflow-y-auto overscroll-contain px-4 pt-1 pb-4"
      >
        <ol className="flex min-w-0 flex-col gap-2 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-2.5 text-caption text-muted-foreground-1">
          <ChecklistItem n={1}>
            Create a custom app at{" "}
            <a href={larkConsoleAppsUrl(region)} target="_blank" rel="noreferrer" className="text-foreground underline-offset-4 hover:underline">
              {larkConsoleAppsUrl(region).replace("https://", "")}
            </a>
            .
          </ChecklistItem>
          <ChecklistItem n={2}>Add the Bot capability.</ChecklistItem>
          <ChecklistItem n={3}>
            Permissions: <code className="font-mono text-micro [overflow-wrap:anywhere] text-foreground">{LARK_REQUIRED_SCOPES.join(", ")}</code>.
          </ChecklistItem>
          <ChecklistItem n={4}>
            Events: <code className="font-mono text-micro [overflow-wrap:anywhere] text-foreground">{LARK_MESSAGE_EVENT}</code> over{" "}
            <span className="text-foreground">long connection</span>.
          </ChecklistItem>
          <ChecklistItem n={5}>Publish, then paste the App ID and Secret below.</ChecklistItem>
        </ol>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label>Cloud</Label>
            <Select value={region} onValueChange={(v) => v && onRegion(v as LarkDomain)}>
              <SelectTrigger className="w-full">
                <SelectValue>{region === "lark" ? "Lark" : "Feishu 飞书"}</SelectValue>
              </SelectTrigger>
              <SelectContent className="flat-overlay">
                <SelectItem value="feishu">Feishu 飞书</SelectItem>
                <SelectItem value="lark">Lark</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor="manual-bot">Captain</Label>
            {onBot ? (
              <BotSelect id="manual-bot" botId={botId} onBot={onBot} bots={bots} loading={loadingBots} selectedTitle={selectedBot?.title} />
            ) : (
              <Input id="manual-bot" readOnly value={selectedBot?.title ?? "Your captain"} />
            )}
          </div>
        </div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor="manual-app-id">App ID</Label>
            <Input id="manual-app-id" value={draft.larkAppId} onChange={(e) => set("larkAppId", e.target.value)} placeholder="cli_a1b2c3…" className="font-mono" autoComplete="off" />
          </div>
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor="manual-secret">App Secret</Label>
            <Input id="manual-secret" type="password" value={draft.larkAppSecret} onChange={(e) => set("larkAppSecret", e.target.value)} placeholder="App secret" className="font-mono" autoComplete="new-password" />
          </div>
        </div>
      </div>
      <DialogFooter className="m-0 shrink-0 items-center sm:justify-between">
        {onBack ? (
          <Button type="button" variant="ghost" size="sm" className="-ml-2 text-muted-foreground-1" onClick={onBack}>
            <ArrowLeft className="size-3.5" />
            Back
          </Button>
        ) : (
          <span className="hidden sm:block" />
        )}
        <div className="flex items-center gap-2">
          <Button type="button" variant="ghost" size="sm" onClick={onDone}>
            Cancel
          </Button>
          <Button variant="plate" type="submit" size="sm" disabled={create.isPending}>
            {create.isPending ? "Connecting…" : "Connect app"}
          </Button>
        </div>
      </DialogFooter>
    </form>
  );
}
