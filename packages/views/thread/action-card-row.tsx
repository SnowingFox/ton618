import * as React from "react";
import type { ToolCallBlock } from "@galaxia/core";
import { ErrorBoundary } from "@galaxia/ui";
import { OutcomeActionCard } from "../outcomes/outcome-action-card";

/**
 * A decision card galaxia added to a captain's turn (`galaxia_action_card`, TON-169): its input
 * names the domain ("outcome" | "automation"), the entity, the request and its kind. The card
 * fetches its own state; this row only routes to the domain's card. Automations (TON-168) mount
 * their card here under `case "automation"`.
 */
export function ActionCardRow({ block }: { block: ToolCallBlock; threadId?: string }): React.JSX.Element | null {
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
    default:
      return null;
  }
  return (
    <div data-slot="action-card-row" data-domain={domain} className="glass-rise-in">
      <ErrorBoundary fallback={null}>{card}</ErrorBoundary>
    </div>
  );
}
