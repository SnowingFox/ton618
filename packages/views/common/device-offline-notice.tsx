import * as React from "react";
import { Cloud } from "lucide-react";
import { Button, cn } from "@ton618/ui";
import { AppLink } from "../navigation";

const OFFLINE_CODES = new Set(["node_unavailable", "node_offline"]);
const OFFLINE_MESSAGE = /host node is offline|device is offline|node .* (is )?not connected/i;

/** One-line copy for a device that isn't reachable (replaces the raw "host node is offline"). */
export const DEVICE_OFFLINE_MESSAGE = "Your device is offline.";

/**
 * True when err says the device (paired computer or devbox host) a request needs is offline:
 * an API error with code node_unavailable / node_offline, or a message from older servers
 * ("host node is offline", "node … is not connected").
 */
export function isDeviceOfflineError(err: unknown): boolean {
  if (err == null) return false;
  if (typeof err === "string") return OFFLINE_MESSAGE.test(err);
  if (typeof err === "object") {
    const code = (err as { code?: unknown }).code;
    if (typeof code === "string" && OFFLINE_CODES.has(code)) return true;
    const message = (err as { message?: unknown }).message;
    if (typeof message === "string") return OFFLINE_MESSAGE.test(message);
  }
  return false;
}

/** The message to show for err: the device-offline line when it applies, else err's own. */
export function deviceAwareErrorMessage(err: unknown, fallback = "Something went wrong."): string {
  if (isDeviceOfflineError(err)) return DEVICE_OFFLINE_MESSAGE;
  if (typeof err === "string") return err || fallback;
  if (err && typeof err === "object" && typeof (err as { message?: unknown }).message === "string") {
    return (err as { message: string }).message || fallback;
  }
  return fallback;
}

export interface DeviceOfflineNoticeProps {
  /** Primary fix: move the work onto a cloud machine. Hidden when not given. */
  onUseCloud?: () => void;
  /** Inline single row (default) or a slightly roomier block. */
  compact?: boolean;
  /** Overrides the one-line message (keep it one line). */
  message?: string;
  className?: string;
}

/**
 * "Your device is offline." with one primary in-app fix (Use a cloud machine) and a quiet
 * link to Devices. Used wherever a request needed a paired device that isn't connected.
 */
export function DeviceOfflineNotice({
  onUseCloud,
  compact = true,
  message = DEVICE_OFFLINE_MESSAGE,
  className,
}: DeviceOfflineNoticeProps): React.JSX.Element {
  return (
    <div
      data-slot="device-offline-notice"
      className={cn(
        "flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2",
        compact ? "text-caption" : "text-label",
        className,
      )}
    >
      <span className="min-w-0 text-muted-foreground-1">{message}</span>
      <span className="ml-auto flex shrink-0 items-center gap-2">
        <AppLink
          to="/devices"
          className="text-caption text-muted-foreground-2 underline-offset-2 transition-colors hover:text-foreground hover:underline"
        >
          Open Devices
        </AppLink>
        {onUseCloud && (
          <Button variant="outline" type="button" size="xs" onClick={onUseCloud}>
            <Cloud className="size-3" />
            <span>Use a cloud machine</span>
          </Button>
        )}
      </span>
    </div>
  );
}
