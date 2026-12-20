import * as React from "react";
import { ArrowLeft } from "lucide-react";
import { useCreateConnector, type LarkDomain } from "@ton618/core";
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
  toast,
} from "@ton618/ui";
import { RegionSegmented, StepIndicator } from "../settings/connectors/lark-connect-dialog";
import {
  LARK_MESSAGE_EVENT,
  LARK_REQUIRED_SCOPES,
  larkConsoleAppsUrl,
  larkRegionLabel,
} from "../settings/connectors/lark-integration-model";
import { LarkQrScan, SuccessCheck, useLarkQrSetup } from "../settings/connectors/lark-qr-setup";

type Step = "pick" | "scan" | "done" | "manual";

/**
 * Connect the workspace's single Lark bot for Workstreams (TON-242): reuses the existing QR
 * device-flow registration (`scope: "workstreams"`) and the manual App ID / App Secret fallback.
 */
export function WorkstreamsLarkConnectDialog({
  onClose,
  startManual = false,
}: {
  onClose: () => void;
  startManual?: boolean;
}): React.JSX.Element {
  const [region, setRegion] = React.useState<LarkDomain>("feishu");
  const [step, setStep] = React.useState<Step>(startManual ? "manual" : "pick");
  const setup = useLarkQrSetup();
  const session = setup.session;

  React.useEffect(() => {
    if (step === "scan" && setup.phase === "success") setStep("done");
  }, [step, setup.phase]);

  const startScan = () => {
    setStep("scan");
    setup.start({ region, scope: "workstreams" });
  };

  const cloud = larkRegionLabel(session?.region ?? region);

  if (step === "manual") {
    return (
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent
          forceBackdrop
          className="flex flex-col gap-0 overflow-hidden p-0 sm:max-w-[480px] flat-overlay"
        >
          <DialogHeader className="shrink-0 px-4 pt-4 pb-3">
            <DialogTitle className="pr-8">Use an existing {larkRegionLabel(region)} app</DialogTitle>
            <DialogDescription>
              Connect one custom app to serve all workstreams in this workspace.
            </DialogDescription>
          </DialogHeader>
          <ManualWorkstreamsLarkForm
            region={region}
            onRegion={setRegion}
            onDone={onClose}
            onBack={startManual ? undefined : () => setStep("pick")}
          />
        </DialogContent>
      </Dialog>
    );
  }

  const botName =
    session?.botName || session?.connector?.lark?.botName || session?.connector?.name || "Your bot";

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        forceBackdrop
        data-slot="workstreams-lark-connect-dialog"
        data-step={step}
        className="gap-5 sm:max-w-[440px] flat-overlay"
      >
        {step === "done" ? (
          <div data-slot="lark-connected" className="flex flex-col items-center gap-3 px-2 pt-4 pb-1 text-center">
            <SuccessCheck size={52} />
            <div className="flex flex-col gap-1">
              <DialogTitle className="text-title-sm leading-snug">
                {botName} is connected for Workstreams
              </DialogTitle>
              <DialogDescription className="text-caption text-muted-foreground-2">
                Add it to an existing {cloud} group, then bind that group from any workstream’s ⋯ menu.
              </DialogDescription>
            </div>
          </div>
        ) : (
          <DialogHeader className="gap-2.5">
            <StepIndicator current={step === "pick" ? 1 : 2} total={2} />
            <div className="flex flex-col gap-1">
              <DialogTitle>
                {step === "pick" ? "Connect Lark for Workstreams" : `Scan with ${cloud}`}
              </DialogTitle>
              <DialogDescription className="text-caption text-muted-foreground-2">
                {step === "pick"
                  ? "One user-created bot serves every workstream in this workspace."
                  : "Creates a Lark bot you own for this workspace’s workstreams."}
              </DialogDescription>
            </div>
          </DialogHeader>
        )}

        {step === "pick" && (
          <div className="flex items-center justify-between gap-3">
            <span id="ws-lark-region-label" className="text-caption text-muted-foreground-1">
              Region
            </span>
            <RegionSegmented value={region} onChange={setRegion} labelledBy="ws-lark-region-label" />
          </div>
        )}

        {step === "scan" && <LarkQrScan region={region} setup={setup} onRetry={startScan} className="py-1" />}

        <DialogFooter className="items-center sm:justify-between">
          {step === "pick" ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="-ml-2 text-muted-foreground-2 hover:text-foreground"
              onClick={() => setStep("manual")}
            >
              Use an existing app
            </Button>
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
              <ArrowLeft className="size-3.5" aria-hidden="true" />
              Back
            </Button>
          ) : (
            <span />
          )}
          <div className="flex items-center gap-2">
            {step === "pick" && (
              <Button variant="outline" type="button" size="sm" onClick={startScan}>
                Show QR code
              </Button>
            )}
            {step === "scan" && (
              <Button type="button" variant="ghost" size="sm" onClick={onClose}>
                Cancel
              </Button>
            )}
            {step === "done" && (
              <Button type="button" variant="outline" size="sm" onClick={onClose}>
                Done
              </Button>
            )}
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ManualWorkstreamsLarkForm({
  region,
  onRegion,
  onDone,
  onBack,
}: {
  region: LarkDomain;
  onRegion: (r: LarkDomain) => void;
  onDone: () => void;
  onBack?: () => void;
}): React.JSX.Element {
  const create = useCreateConnector();
  const [name, setName] = React.useState("");
  const [appId, setAppId] = React.useState("");
  const [appSecret, setAppSecret] = React.useState("");
  const cloud = larkRegionLabel(region);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!appId.trim()) {
      toast.error("App ID is required.");
      return;
    }
    if (!appSecret.trim()) {
      toast.error("App Secret is required.");
      return;
    }
    create.mutate(
      {
        kind: "lark",
        scope: "workstreams",
        name: name.trim() || undefined,
        enabled: true,
        lark: {
          appId: appId.trim(),
          appSecret: appSecret.trim(),
          domain: region,
        },
      },
      {
        onSuccess: () => {
          toast.success(`Connected ${cloud} app ${appId.trim()}`);
          onDone();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col">
      <div
        data-slot="dialog-body"
        className="flex min-h-0 flex-1 flex-col gap-4 overflow-x-hidden overflow-y-auto overscroll-contain px-4 pt-1 pb-4"
      >
        <ol className="flex min-w-0 flex-col gap-1.5 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-2.5 text-caption text-muted-foreground-1">
          <li className="min-w-0 break-words">
            1. Create a custom app at{" "}
            <a
              href={larkConsoleAppsUrl(region)}
              target="_blank"
              rel="noreferrer"
              className="text-foreground underline-offset-4 hover:underline"
            >
              {larkConsoleAppsUrl(region).replace("https://", "")}
            </a>{" "}
            and enable the Bot capability.
          </li>
          <li className="min-w-0 break-words">
            2. Scopes:{" "}
            <code className="font-mono text-micro [overflow-wrap:anywhere] text-foreground">
              {LARK_REQUIRED_SCOPES.join(", ")}
            </code>
            .
          </li>
          <li className="min-w-0 break-words">
            3. Events:{" "}
            <code className="font-mono text-micro [overflow-wrap:anywhere] text-foreground">
              {LARK_MESSAGE_EVENT}
            </code>{" "}
            over long connection, then publish.
          </li>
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
            <Label htmlFor="ws-lark-name">Bot name (optional)</Label>
            <Input
              id="ws-lark-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Workstreams"
            />
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor="ws-lark-app-id">App ID</Label>
            <Input
              id="ws-lark-app-id"
              value={appId}
              onChange={(e) => setAppId(e.target.value)}
              placeholder="cli_a1b2c3…"
              className="font-mono"
              autoComplete="off"
            />
          </div>
          <div className="flex min-w-0 flex-col gap-1.5">
            <Label htmlFor="ws-lark-secret">App Secret</Label>
            <Input
              id="ws-lark-secret"
              type="password"
              value={appSecret}
              onChange={(e) => setAppSecret(e.target.value)}
              placeholder="App secret"
              className="font-mono"
              autoComplete="new-password"
            />
          </div>
        </div>
      </div>

      <DialogFooter className="m-0 shrink-0 items-center sm:justify-between">
        {onBack ? (
          <Button type="button" variant="ghost" size="sm" className="-ml-2 text-muted-foreground-1" onClick={onBack}>
            <ArrowLeft className="size-3.5" aria-hidden="true" />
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
