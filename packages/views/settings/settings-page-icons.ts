import type * as React from "react";
import {
  Activity, ArrowDownCircle, BarChart3, Blocks, Building2, CircleUser, Cpu, CreditCard, FileText, GitBranch, KeyRound,
  Keyboard, Palette, Plug, Server, SlidersHorizontal, Sparkles, Users,
} from "lucide-react";

type Icon = React.ComponentType<{ className?: string; strokeWidth?: number }>;

const PAGE_ICONS: Record<string, Icon> = {
  general: SlidersHorizontal,
  appearance: Palette,
  profile: CircleUser,
  shortcuts: Keyboard,
  models: Sparkles,
  harnesses: Cpu,
  instructions: FileText,
  mcp: Plug,
  "account-integrations": Blocks,
  api: KeyRound,
  devices: Server,
  git: GitBranch,
  organization: Building2,
  members: Users,
  integrations: Blocks,
  billing: CreditCard,
  usage: BarChart3,
  diagnostics: Activity,
  updates: ArrowDownCircle,
};

export function settingsPageIcon(slug: string): Icon {
  return PAGE_ICONS[slug] ?? SlidersHorizontal;
}
