import * as React from "react";
import { Ton618ApiError, type EarlierDevicePrompt } from "@ton618/core";

/** The earlier device a refused approval names (409 `confirm_earlier_device`), else null. */
export function earlierDevicePrompt(error: unknown): EarlierDevicePrompt | null {
  if (!(error instanceof Ton618ApiError) || error.code !== "confirm_earlier_device") return null;
  const details = error.details as Partial<EarlierDevicePrompt> | undefined;
  return details?.earlierDevice?.nodeId
    ? { earlierDevice: details.earlierDevice, hostname: details.hostname ?? "" }
    : null;
}

/**
 * Shown before the approval that gives a computer its earlier device back (TON-367). Two different
 * host names mean a renamed computer, or its pairing copied to another one.
 */
export function EarlierDeviceNotice({ prompt }: { prompt: EarlierDevicePrompt }): React.JSX.Element {
  const { earlierDevice: device, hostname } = prompt;
  const sameHost = hostname.toLowerCase() === device.hostname.toLowerCase();
  return (
    <div data-slot="earlier-device" role="status" className="flex flex-col gap-1 text-caption text-muted-foreground-1">
      <p>
        <span className="font-medium text-foreground">This is {device.name}, paired before.</span> It keeps its
        projects, folders and threads.
      </p>
      {!sameHost && (
        <p data-slot="earlier-device-hosts">
          It was <span className="font-mono text-foreground">{device.hostname}</span> then and is{" "}
          <span className="font-mono text-foreground">{hostname}</span> now. If that is another computer, don't approve
          it: the device would move there and the earlier computer would be disconnected.
        </p>
      )}
    </div>
  );
}
