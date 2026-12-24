import * as React from "react";
import { ChevronDown } from "lucide-react";
import { useSetCrewPerSandbox, type CloudConfig } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  toast,
} from "@ton618/ui";

const text = (crew: number) => (crew === 1 ? "1, never share" : `Up to ${crew}`);

/** Settings › Usage › Sandboxes: how many crew may work in one sandbox (TON-430). The captain decides for each task. */
export function CrewPerSandboxPicker({ config }: { config: CloudConfig }): React.JSX.Element | null {
  const save = useSetCrewPerSandbox();
  const { crewPerSandbox: crew = 0, maxCrewPerSandbox: most = 0 } = config;
  if (!config.canSetDefaultSize || crew < 1 || most < 2) return null;
  const pick = (value: string) => {
    if (save.isPending || (Number(value) === crew && config.crewPerSandboxSet)) return;
    save.mutate({ crew: Number(value) }, { onError: (error) => toast.error(error.message) });
  };
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            data-slot="crew-per-sandbox-picker"
            aria-label={`Crew per sandbox: ${text(crew)}`}
            disabled={save.isPending}
            className="-mx-1 h-7 min-w-0 gap-1 px-1 text-caption font-normal text-muted-foreground-1"
          />
        }
      >
        <span className="truncate tabular-nums">{text(crew)}</span>
        {save.isPending ? <DotGridLoader size={12} label="Saving" /> : <ChevronDown className="size-3 shrink-0" />}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-72 max-w-[calc(100vw-24px)] flat-overlay">
        <DropdownMenuRadioGroup value={String(crew)} onValueChange={pick} aria-label="Crew per sandbox">
          {Array.from({ length: most }, (_, i) => i + 1).map((n) => (
            <DropdownMenuRadioItem key={n} value={String(n)} className="tabular-nums">
              {text(n)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <p className="px-2 py-1.5 text-micro text-muted-foreground-2">
          The captain decides for each task. Crew in one sandbox share its CPU and memory, and each has its own branch.
        </p>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
