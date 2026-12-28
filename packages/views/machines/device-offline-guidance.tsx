/**
 * Restrained, Capy-style reconnect guidance for offline devices (TON-595):
 * - A quiet `Info` popover on offline rows in the Devices list.
 * - A compact flat reconnect section inside the Device settings drawer.
 */
import * as React from "react";
import { Check, Copy, Info } from "lucide-react";
import type { PairedDevice } from "@ton618/core";
import { Button, Popover, PopoverContent, PopoverTrigger, copyText } from "@ton618/ui";
import { deviceOfflineGuidance } from "./device-offline-hint";

function CopyableCommandLine({ command }: { command: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  const timerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);

  React.useEffect(() => {
    setCopied(false);
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, [command]);

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation();
    void copyText(command).then((ok) => {
      if (!ok) return;
      setCopied(true);
      if (timerRef.current) clearTimeout(timerRef.current);
      timerRef.current = setTimeout(() => setCopied(false), 2000);
    });
  };

  return (
    <div
      data-slot="offline-command"
      className="flex min-w-0 items-center gap-2 rounded-[var(--radius-button)] bg-section py-1.5 pr-1.5 pl-2.5"
    >
      <code className="min-w-0 flex-1 truncate font-mono text-caption text-foreground select-all">
        {command}
      </code>
      <Button
        variant="ghost"
        size="sm"
        type="button"
        aria-label={`Copy ${command}`}
        onClick={handleCopy}
        className="h-6 shrink-0 px-2 text-caption text-muted-foreground-1 hover:text-foreground"
      >
        {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        <span>{copied ? "Copied" : "Copy"}</span>
      </Button>
    </div>
  );
}

/** Quiet info popover shown on an offline device row in the Devices list. */
export function DeviceOfflinePopover({ device }: { device: PairedDevice }): React.JSX.Element | null {
  const guidance = deviceOfflineGuidance(device);
  if (!guidance) return null;

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="icon-xs"
            type="button"
            aria-label={`How to reconnect ${device.name}`}
            title="How to reconnect"
            className="text-muted-foreground-2 hover:text-foreground"
            onClick={(e) => e.stopPropagation()}
          />
        }
      >
        <Info className="size-3.5" strokeWidth={1.7} />
      </PopoverTrigger>
      <PopoverContent
        align="end"
        sideOffset={6}
        data-slot="device-offline-popover"
        className="w-[300px] p-3 text-caption"
        onClick={(e) => e.stopPropagation()}
      >
        <p className="truncate text-label font-medium text-foreground">Reconnect {device.name}</p>
        <p className="mt-0.5 text-caption text-muted-foreground-2">
          {guidance.lastSeen ? `Offline · last seen ${guidance.lastSeen}` : "Offline"}
        </p>
        <div className="mt-2.5 flex flex-col gap-2">
          {guidance.mode === "desktop" ? (
            <>
              <p className="leading-relaxed text-muted-foreground-1">
                Open <span className="font-medium text-foreground">TON 618</span> on {device.name} to reconnect.
              </p>
              <p className="leading-relaxed text-muted-foreground-2">
                Once signed in, its background service auto-starts on boot and reconnects automatically.
              </p>
            </>
          ) : (
            <>
              <p className="text-muted-foreground-1">Run on {device.name}:</p>
              <CopyableCommandLine command={guidance.startCommand} />
              <p className="leading-relaxed text-muted-foreground-2">
                Check with <code className="font-mono text-foreground">{guidance.statusCommand}</code>, or re-pair from
                Add a device. The service auto-starts on boot.
              </p>
            </>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** Compact flat guidance block inside the Device settings drawer. */
export function DeviceOfflineDrawerGuidance({ device }: { device: PairedDevice }): React.JSX.Element | null {
  const guidance = deviceOfflineGuidance(device);
  if (!guidance) return null;

  return (
    <div data-slot="device-offline-guidance" className="flex flex-col gap-1.5 px-4 py-2.5">
      {guidance.mode === "desktop" ? (
        <p className="text-caption leading-relaxed text-muted-foreground-1">
          Open <span className="font-medium text-foreground">TON 618</span> on {device.name} to reconnect. Its
          background service auto-starts on boot and reconnects automatically.
        </p>
      ) : (
        <>
          <CopyableCommandLine command={guidance.startCommand} />
          <p className="text-caption leading-relaxed text-muted-foreground-2">
            Run on {device.name}, or check with <code className="font-mono text-foreground">{guidance.statusCommand}</code>.
            Auto-starts on boot and reconnects automatically.
          </p>
        </>
      )}
    </div>
  );
}
