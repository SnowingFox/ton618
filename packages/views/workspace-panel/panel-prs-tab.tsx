import * as React from "react";
import type { PullRequestInfo } from "@ton618/core";
import { PRStacksSection } from "./pr-stacks-section";

export interface PanelPRsTabProps {
  pullRequests: PullRequestInfo[];
  isLoading: boolean;
  error: Error | null;
  onRetry: () => void;
}

export function PanelPRsTab({
  pullRequests,
  isLoading,
  error,
  onRetry,
}: PanelPRsTabProps): React.JSX.Element {
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3">
      <PRStacksSection
        pullRequests={pullRequests}
        isLoading={isLoading}
        error={error}
        onRetry={onRetry}
        hideHeader
        showFilters
        defaultLimit={10}
      />
    </div>
  );
}
