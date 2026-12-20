import * as React from "react";
import type { ToolCallBlock } from "@ton618/core";
import { ErrorBoundary } from "@ton618/ui";
import { OutcomeActionCard } from "../outcomes/outcome-action-card";
import { PreviewActionCard } from "../previews/preview-action-card";

/**
 * A decision or artifact card ton618 added to a turn (`ton618_action_card`, TON-169 / TON-253):
 * its input names the domain ("outcome" | "preview" | "automation"), the entity, and its metadata.
 */
export function ActionCardRow({
  block,
  threadId,
}: {
  block: ToolCallBlock;
  threadId?: string;
}): React.JSX.Element | null {
  const input = (block.input && typeof block.input === "object" ? block.input : {}) as Record<string, unknown>;
  const domain = typeof input.domain === "string" ? input.domain : "";
  const entityId = typeof input.entityId === "string" ? input.entityId : "";
  const requestId = typeof input.requestId === "string" ? input.requestId : "";
  const kind = typeof input.kind === "string" ? input.kind : "";
  if (!entityId || !requestId) return null;
  let card: React.ReactNode = null;
  switch (domain) {
    case "outcome":
      card = <OutcomeActionCard entityId={entityId} requestId={requestId} kind={kind} />;
      break;
    case "preview":
      card = (
        <PreviewActionCard
          previewId={entityId}
          threadId={threadId}
          fallbackKind={kind}
          fallbackTitle={typeof input.title === "string" ? input.title : undefined}
          fallbackPort={typeof input.port === "number" ? input.port : undefined}
          fallbackFilePath={typeof input.filePath === "string" ? input.filePath : undefined}
        />
      );
      break;
    default:
      return null;
  }
  return (
    <div data-slot="action-card-row" data-domain={domain} className="glass-rise-in">
      <ErrorBoundary fallback={null}>{card}</ErrorBoundary>
    </div>
  );
}
