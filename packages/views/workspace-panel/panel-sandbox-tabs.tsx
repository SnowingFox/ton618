import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { ErrorBoundary, type SideSheetPresentation } from "@ton618/ui";
import { DesktopTab } from "./desktop-tab";
import { PreviewTab } from "./preview-tab";

export interface PanelSandboxTabsProps {
  threadId: string;
  activeDesktopId: string | null;
  activePreviewId: string | null;
  liveSandbox: CloudSandbox | null | undefined;
  sandboxLoaded: boolean;
  canEdit: boolean;
  desktopExpanded: boolean;
  presentation: SideSheetPresentation;
  onSandboxResolved: (fromId: string, resolvedId: string) => void;
  onToggleDesktopExpand: () => void;
  onClosePreview: (previewId: string) => void;
}

/** Renders the active Cloud sandbox interactive view (Remote Desktop or Sandbox Preview). */
export function PanelSandboxTabs({
  threadId,
  activeDesktopId,
  activePreviewId,
  liveSandbox,
  sandboxLoaded,
  canEdit,
  desktopExpanded,
  presentation,
  onSandboxResolved,
  onToggleDesktopExpand,
  onClosePreview,
}: PanelSandboxTabsProps): React.JSX.Element | null {
  if (activeDesktopId) {
    return (
      <ErrorBoundary resetKeys={[threadId]} title="Couldn't show desktop">
        <DesktopTab
          key={`${threadId}:desktop`}
          threadId={threadId}
          sandboxId={activeDesktopId}
          sandbox={liveSandbox}
          sandboxLoaded={sandboxLoaded}
          canEdit={canEdit}
          onSandboxResolved={(id) => onSandboxResolved(activeDesktopId, id)}
          expanded={desktopExpanded}
          onToggleExpand={presentation === "docked" ? onToggleDesktopExpand : undefined}
        />
      </ErrorBoundary>
    );
  }
  if (activePreviewId) {
    return (
      <ErrorBoundary resetKeys={[threadId, activePreviewId]} title="Couldn't show preview">
        <PreviewTab
          key={`${threadId}:preview:${activePreviewId}`}
          threadId={threadId}
          previewId={activePreviewId}
          canEdit={canEdit}
          onClose={() => onClosePreview(activePreviewId)}
        />
      </ErrorBoundary>
    );
  }
  return null;
}
