import * as React from "react";
import { useConnectors, type WorkstreamCard } from "@ton618/core";
import { LarkLogo, Popover, PopoverContent, PopoverTrigger } from "@ton618/ui";
import { StatusDot } from "../settings/settings-page-header";
import {
  larkConnectionPhase, larkConnectionView, workstreamsLarkConnector,
} from "../settings/connectors/lark-integration-model";
import { PanelIconButton } from "../workspace-panel/issue-primitives";
import { WorkstreamsLarkBlock } from "./workstreams-lark-block";

export function WorkstreamsLarkPopover({ workstreams }: {
  workstreams: readonly WorkstreamCard[];
}): React.JSX.Element {
  const connectors = useConnectors();
  const bot = workstreamsLarkConnector(connectors.data ?? []);
  const view = bot ? larkConnectionView(larkConnectionPhase(bot)) : undefined;
  return (
    <Popover>
      <PopoverTrigger
        render={
          <PanelIconButton
            className="relative"
            aria-label="Lark for Workstreams"
            title={view ? `Lark · ${view.label}` : "Set up Lark"}
          />
        }
      >
        <LarkLogo size={16} aria-hidden="true" />
        {view && (
          <span className="absolute right-0 bottom-0 flex rounded-full bg-panel p-px">
            <StatusDot tone={view.tone} />
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent
        align="end"
        aria-label="Lark for Workstreams"
        className="max-h-[min(75dvh,var(--available-height))] w-[min(36rem,calc(100vw-1.5rem))] overflow-y-auto p-0"
      >
        <WorkstreamsLarkBlock workstreams={workstreams} />
      </PopoverContent>
    </Popover>
  );
}
