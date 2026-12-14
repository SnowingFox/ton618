import * as React from "react";
import { ArrowRight } from "lucide-react";
import { useBotIntegrations, useConnectors } from "@ton618/core";
import { LarkLogo, Skeleton } from "@ton618/ui";
import { botLarkConnectors } from "../settings/connectors/lark-integration-model";
import { integrationSummaryLine } from "./integrations-model";
import { CollapsibleGroup, IssueStatusIcon, SectionHeader } from "./issue-primitives";

/**
 * Overview › Integrations: one compact line per connected chat app ("Lark · 2 DMs · 1 group ·
 * 3 active · 1 issue today") with a link to the Integrations view. Renders nothing at all when
 * the captain has no connector, so captains without Lark never see a skeleton or a shift.
 */
export function IntegrationsSummarySection({
  botId,
  onOpen,
}: {
  botId: string;
  onOpen: () => void;
}): React.JSX.Element | null {
  const connectorsQuery = useConnectors();
  const hasConnector = botLarkConnectors(connectorsQuery.data ?? [], botId).length > 0;
  const query = useBotIntegrations(botId, { enabled: hasConnector });
  const [open, setOpen] = React.useState(true);

  if (!hasConnector) return null;
  const providers = query.data?.providers ?? [];
  if (!query.isLoading && providers.length === 0) return null;
  const needsYou = providers.reduce((n, p) => n + p.needsYou, 0);

  return (
    <section data-section="integrations" className="flex flex-col gap-0.5">
      <SectionHeader
        label="Integrations"
        count={query.isLoading ? null : needsYou > 0 ? needsYou : null}
        open={open}
        onToggle={() => setOpen((v) => !v)}
      />
      <CollapsibleGroup open={open}>
        <div className="flex flex-col pt-0.5">
          {query.isLoading ? (
            <div className="flex items-center gap-2 px-1.5 py-1.5" aria-hidden="true">
              <Skeleton className="size-3.5 rounded-[3px]" />
              <Skeleton className="h-3 w-3/5 rounded-[3px]" />
            </div>
          ) : (
            providers.map((p) => (
              <button
                key={p.connectorId}
                type="button"
                onClick={onOpen}
                data-slot="integrations-summary-row"
                className="group/int flex w-full cursor-pointer items-start gap-2 rounded-md px-1.5 py-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
              >
                <LarkLogo size={14} className="mt-[3px] shrink-0" />
                <span className="min-w-0 flex-1 text-label text-foreground/90 tabular-nums group-hover/int:text-foreground">
                  {integrationSummaryLine(p)}
                </span>
                {p.needsYou > 0 && (
                  <span className="mt-px inline-flex shrink-0 items-center gap-1 text-caption font-medium text-foreground tabular-nums">
                    <IssueStatusIcon status="needs_you" size={12} />
                    {p.needsYou}
                  </span>
                )}
                <span className="mt-px inline-flex shrink-0 items-center gap-0.5 text-caption text-muted-foreground-2 group-hover/int:text-foreground">
                  Open
                  <ArrowRight className="size-3" aria-hidden="true" />
                </span>
              </button>
            ))
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
