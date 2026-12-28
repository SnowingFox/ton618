import * as React from "react";
import { Activity, ArrowUpRight, Check, Copy, KeyRound, MessageCircle } from "lucide-react";
import type { LarkDomain } from "@ton618/core";
import { Button, Switch, buttonVariants, cn, copyText, toast } from "@ton618/ui";
import { larkBotChatUrl, larkConsoleUrl, larkRegionLabel } from "../settings/connectors/lark-integration-model";
import type { ConnectorWithAgentMeta } from "./connectors-hub-model";

const SECTION_HEADING = "mb-2 text-[11.5px] font-medium text-muted-foreground-2";
const ROW_TRIGGER =
  "-mr-2 inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] px-2 text-[12.5px] font-medium text-foreground transition-colors duration-100 hover:bg-secondary outline-none focus-visible:ring-1 focus-visible:ring-ring/35";

/** Borderless 34px key-value property row (Capy 0.13.1 flat drawer anatomy). */
export function DrawerPropertyRow({
  label,
  children,
}: React.PropsWithChildren<{ label: string }>): React.JSX.Element {
  return (
    <div className="flex min-h-[34px] items-center justify-between gap-3">
      <span className="shrink-0 text-caption text-muted-foreground-2">{label}</span>
      <span className="flex min-w-0 items-center justify-end gap-1.5 text-right text-[12.5px] text-foreground">
        {children}
      </span>
    </div>
  );
}

function IconCopyButton({ text, label }: { text: string; label: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  const timer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  React.useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );
  const onCopy = () => {
    void copyText(text).then((ok) => {
      if (!ok) {
        toast.error("Couldn’t copy to clipboard");
        return;
      }
      setCopied(true);
      if (timer.current) clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1600);
    });
  };
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      aria-label={copied ? "Copied" : label}
      onClick={onCopy}
      className="text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
    >
      {copied ? (
        <Check className="size-3.5 text-success" strokeWidth={1.75} />
      ) : (
        <Copy className="size-3.5" strokeWidth={1.75} />
      )}
    </Button>
  );
}

/**
 * Flat Connection section of ConnectorDetailDrawer:
 * - Clean 2-column inspector rows (Enabled, App ID, Credentials, Console) matching Agent above.
 * - Balanced 2-button compact secondary row (Test connection, Open in Feishu/Lark) below.
 */
export function ConnectorConnectionSection({
  connector: c,
  region,
  canManage,
  toggling,
  testing,
  onToggleEnabled,
  onTest,
  onEditCredentials,
}: {
  connector: ConnectorWithAgentMeta;
  region: LarkDomain;
  canManage: boolean;
  toggling: boolean;
  testing: boolean;
  onToggleEnabled: (enabled: boolean) => void;
  onTest: () => void;
  onEditCredentials: () => void;
}): React.JSX.Element {
  const appId = c.lark?.appId ?? "";
  const cloudRegion = larkRegionLabel(region);
  const showOpenChat = c.kind === "lark" && Boolean(appId);
  const showActionRow = canManage || showOpenChat;

  return (
    <section aria-label="Connection" className="px-5 py-4">
      <h3 className={SECTION_HEADING}>Connection</h3>

      <div className="flex flex-col">
        <DrawerPropertyRow label="Enabled">
          <Switch
            aria-label={c.enabled ? "Pause connector" : "Resume connector"}
            checked={c.enabled}
            disabled={!canManage || toggling}
            onCheckedChange={(checked) => onToggleEnabled(Boolean(checked))}
          />
        </DrawerPropertyRow>

        {appId && (
          <DrawerPropertyRow label="App ID">
            <span className="font-mono text-caption text-muted-foreground-1">{appId}</span>
            <IconCopyButton text={appId} label="Copy App ID" />
          </DrawerPropertyRow>
        )}

        {canManage && (
          <DrawerPropertyRow label="Credentials">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={onEditCredentials}
              className={ROW_TRIGGER}
            >
              <KeyRound className="size-3.5 text-muted-foreground-2" strokeWidth={1.75} />
              Edit
            </Button>
          </DrawerPropertyRow>
        )}

        {c.kind === "lark" && appId && (
          <DrawerPropertyRow label={`${cloudRegion} Console`}>
            <a
              href={larkConsoleUrl(region, appId)}
              target="_blank"
              rel="noreferrer"
              className={ROW_TRIGGER}
            >
              Open
              <ArrowUpRight className="size-3.5 text-muted-foreground-2" strokeWidth={1.75} />
            </a>
          </DrawerPropertyRow>
        )}
      </div>

      {(c.lastError || c.notice) && (
        <p className={cn("pt-1.5 text-caption", c.lastError ? "text-destructive" : "text-muted-foreground-2")}>
          {c.lastError || c.notice}
        </p>
      )}

      {showActionRow && (
        <div
          data-slot="connector-drawer-actions"
          className={cn(
            "mt-3 grid gap-2",
            canManage && showOpenChat ? "grid-cols-2" : "grid-cols-1",
          )}
        >
          {canManage && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={testing}
              onClick={onTest}
              className="h-7 justify-center gap-1.5 rounded-[6px] text-caption font-medium"
            >
              <Activity className="size-3.5 text-muted-foreground-1" strokeWidth={1.75} />
              {testing ? "Testing…" : "Test connection"}
            </Button>
          )}
          {showOpenChat && (
            <a
              href={larkBotChatUrl(region, appId)}
              target="_blank"
              rel="noreferrer"
              className={cn(
                buttonVariants({ variant: "outline", size: "sm" }),
                "h-7 justify-center gap-1.5 rounded-[6px] text-caption font-medium",
              )}
            >
              <MessageCircle className="size-3.5 text-muted-foreground-1" strokeWidth={1.75} />
              Open in {cloudRegion}
            </a>
          )}
        </div>
      )}
    </section>
  );
}
