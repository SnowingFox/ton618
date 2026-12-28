import * as React from "react";
import { Check, Copy, ExternalLink, MessageSquare, Pencil, Zap } from "lucide-react";
import type { LarkDomain } from "@ton618/core";
import { Button, Switch, cn, copyText, toast } from "@ton618/ui";
import { larkBotChatUrl, larkConsoleUrl, larkRegionLabel } from "../settings/connectors/lark-integration-model";
import type { ConnectorWithAgentMeta } from "./connectors-hub-model";

const SECTION_HEADING = "mb-2 text-[11.5px] font-medium text-muted-foreground-2";
const GHOST_ACTION =
  "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 sm:gap-1.5 rounded-[6px] px-1.5 sm:px-2 text-caption font-normal whitespace-nowrap text-muted-foreground-1 transition-colors duration-100 hover:bg-secondary hover:text-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/35 disabled:pointer-events-none disabled:opacity-50";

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
        <Check className="size-3.5 text-success" strokeWidth={1.6} />
      ) : (
        <Copy className="size-3.5" strokeWidth={1.5} />
      )}
    </Button>
  );
}

/** Flat Connection section of ConnectorDetailDrawer: Enabled switch, App ID + icon copy, single-line actions. */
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
      </div>

      {(c.lastError || c.notice) && (
        <p className={cn("pt-1.5 text-caption", c.lastError ? "text-destructive" : "text-muted-foreground-2")}>
          {c.lastError || c.notice}
        </p>
      )}

      <div
        data-slot="connector-drawer-actions"
        className="-mx-1.5 mt-2 flex flex-nowrap items-center gap-0.5 overflow-x-auto no-scrollbar sm:-mx-2"
      >
        {canManage && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={testing}
            onClick={onTest}
            className={GHOST_ACTION}
          >
            <Zap className="size-3.5 text-muted-foreground-2" strokeWidth={1.5} />
            {testing ? "Testing…" : "Test"}
          </Button>
        )}
        {c.kind === "lark" && appId && (
          <a
            href={larkBotChatUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className={GHOST_ACTION}
          >
            <MessageSquare className="size-3.5 text-muted-foreground-2" strokeWidth={1.5} />
            <span>
              Open<span className="hidden sm:inline"> in {cloudRegion}</span>
            </span>
          </a>
        )}
        {c.kind === "lark" && appId && (
          <a
            href={larkConsoleUrl(region, appId)}
            target="_blank"
            rel="noreferrer"
            className={GHOST_ACTION}
          >
            Console
            <ExternalLink className="size-3 text-muted-foreground-3" strokeWidth={1.5} />
          </a>
        )}
        {canManage && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={onEditCredentials}
            className={GHOST_ACTION}
          >
            <Pencil className="size-3.5 text-muted-foreground-2" strokeWidth={1.5} />
            Credentials
          </Button>
        )}
      </div>
    </section>
  );
}
