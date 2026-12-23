import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { PropertyChip } from "@ton618/ui";
import { isCloudSandboxLive } from "./cloud-model";

/** What is special about how long this sandbox is kept: its date is over, or it can't be paused. */
export function KeptChips({ sandbox: sb, now }: { sandbox: CloudSandbox; now: number }): React.JSX.Element | null {
  const past = sb.used && sb.keepUntil && Date.parse(sb.keepUntil) <= now && isCloudSandboxLive(sb);
  const until = sb.keepUntil && new Date(Date.parse(sb.keepUntil)).toLocaleString();
  return (
    <>
      {past && (
        <PropertyChip>
          <span title={`Its date was ${until}. It is still there, and the next message goes on in it.`}>Kept past its date</span>
        </PropertyChip>
      )}
      {sb.display === "running" && sb.pauseError && (
        <PropertyChip>
          <span title={`${sb.pauseError}. It runs on${until ? ` and is kept at least until ${until}` : ""}.`}>Can't be paused</span>
        </PropertyChip>
      )}
    </>
  );
}
