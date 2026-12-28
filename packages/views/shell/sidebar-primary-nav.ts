import type * as React from "react";
import { Compass, Radar, Server, Workflow } from "lucide-react";

export interface SidebarPrimaryNavItem {
  to: string;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
  match: (pathname: string) => boolean;
}

/** The shell's Fleet-like primary destinations, including the Workstreams index. */
export const SIDEBAR_PRIMARY_NAV: readonly SidebarPrimaryNavItem[] = [
  {
    to: "/devices",
    label: "Devices",
    icon: Server,
    match: (p) => p.startsWith("/devices") || p.startsWith("/machines") || p.startsWith("/devboxes"),
  },
  {
    to: "/fleet",
    label: "Fleet",
    icon: Radar,
    match: (p) => p.startsWith("/fleet"),
  },
  {
    to: "/captains",
    label: "Captains",
    icon: Compass,
    match: (p) => p === "/captains" || p.startsWith("/captains/connectors") || p.startsWith("/captains/outcomes") || p.startsWith("/captains/automations"),
  },
  {
    to: "/workstreams",
    label: "Workstreams",
    icon: Workflow,
    match: (p) => p === "/workstreams" || p.startsWith("/workstreams/"),
  },
];
