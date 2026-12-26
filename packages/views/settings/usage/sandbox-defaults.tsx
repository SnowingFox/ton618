import type * as React from "react";
import type { CloudConfig } from "@ton618/core";
import { cn } from "@ton618/ui";
import { CloudSizePicker } from "../../cloud/cloud-size-picker";
import { CrewPerSandboxPicker } from "../../cloud/crew-per-sandbox-picker";

/** What an admin sets for all new sandboxes of the workspace. Nothing for everybody else. */
export function SandboxDefaults({ config, className }: { config: CloudConfig | undefined; className?: string }): React.JSX.Element | null {
  if (!config?.canSetDefaultSize || config.sizes.length === 0) return null;
  return (
    <div className={cn("flex flex-col text-caption text-muted-foreground-1", className)}>
      <div className="flex min-h-7 items-center justify-between gap-3">
        <span>Default size</span>
        <CloudSizePicker config={config} />
      </div>
      {(config.maxCrewPerSandbox ?? 0) > 1 && (
        <div className="flex min-h-7 items-center justify-between gap-3">
          <span>Crew per sandbox</span>
          <CrewPerSandboxPicker config={config} />
        </div>
      )}
    </div>
  );
}
