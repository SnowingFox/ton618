import type * as React from "react";
import {
  BookMarked, Bot, CalendarClock, CircleDot, FileDiff, Files, GitPullRequest, HardDrive, LayoutGrid, Plug, Plus, Settings2, Target, Workflow,
} from "lucide-react";
import type { WorkspacePanelTab } from "./workspace-panel-store";

export const TAB_META: Record<WorkspacePanelTab, { label: string; Icon: React.ComponentType<{ className?: string; strokeWidth?: number }> }> = {
  new: { label: "New tab", Icon: Plus },
  overview: { label: "Overview", Icon: LayoutGrid },
  flows: { label: "Flows", Icon: Workflow },
  outcomes: { label: "Outcomes", Icon: Target },
  issues: { label: "Issues", Icon: CircleDot },
  drive: { label: "Drive", Icon: HardDrive },
  memory: { label: "Memory", Icon: BookMarked },
  integrations: { label: "Integrations", Icon: Plug },
  automations: { label: "Automations", Icon: CalendarClock },
  files: { label: "Files", Icon: Files },
  setup: { label: "Setup", Icon: Settings2 },
  changes: { label: "Changes", Icon: FileDiff },
  prs: { label: "Pull requests", Icon: GitPullRequest },
  subagent: { label: "Subagent", Icon: Bot },
};
