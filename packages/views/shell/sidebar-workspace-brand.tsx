import * as React from "react";
import { Building2, Check, ChevronsUpDown, Plus, Users } from "lucide-react";
import {
  isAdminPrincipal,
  useAuthMe,
  useBootstrap,
  useNodes,
  useProviders,
  useQuotas,
  useSwitchWorkspace,
  useWhoAmI,
  useWorkspaceWsStatus,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Pressable,
  Ton618Mark,
  toast,
} from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { CreateWorkspaceDialog, SidebarAccountMenu } from "./sidebar-account-menu";
import { SidebarFooterNav } from "./sidebar-footer-nav";

/**
 * Account footer (Capy bottom bar, ref-22/26): the avatar with a tiny online dot, then the page
 * icons. Name, status, Settings, theme, workspaces and log out live in the avatar's menu.
 */
export function SidebarAccountFooter({
  onCloseMobile,
}: {
  onCloseMobile?: () => void;
}): React.JSX.Element {
  const nodesQuery = useNodes();
  const providersQuery = useProviders();
  const quotasQuery = useQuotas();
  const wsStatus = useWorkspaceWsStatus();
  const whoamiQuery = useWhoAmI();
  const isAdmin = isAdminPrincipal(whoamiQuery.data);

  const nodes = nodesQuery.data ?? [];
  const onlineNodeCount = nodes.filter((n) => n.status === "online").length;
  const hasMagpie = React.useMemo(() => {
    const providers = providersQuery.data ?? [];
    const quotas = quotasQuery.data ?? [];
    return (
      providers.some((p) => p.routeKind === "magpie" || p.kind === "magpie") ||
      quotas.some((q) => q.source === "magpie" || q.provider === "magpie")
    );
  }, [providersQuery.data, quotasQuery.data]);

  const online = onlineNodeCount > 0 || wsStatus === "connected";
  const connecting = wsStatus === "connecting" || wsStatus === "reconnecting";
  const text = online
    ? onlineNodeCount > 1
      ? `${onlineNodeCount} nodes`
      : "Online"
    : connecting
      ? "Connecting…"
      : "Offline";
  const title =
    onlineNodeCount > 0
      ? `${onlineNodeCount} ${onlineNodeCount === 1 ? "node" : "nodes"} online`
      : wsStatus === "connected"
        ? "Local node online"
        : text;

  return (
    <div
      data-slot="sidebar-account-footer"
      className="flex items-center justify-between gap-1 border-t-[0.5px] border-border-1 px-2 py-2"
    >
      <SidebarAccountMenu
        status={{ online, connecting, text, title, hasMagpie }}
        isAdmin={isAdmin}
        onCloseMobile={onCloseMobile}
      />
      <SidebarFooterNav onNavigate={onCloseMobile} />
    </div>
  );
}

/**
 * Brand header with a sleek workspace switcher when the user belongs to multiple workspaces
 * or is signed in; falls back to the classic `Ton618Mark + ton618` link in single-workspace local mode.
 */
export function SidebarWorkspaceBrand({
  onCloseMobile,
}: {
  onCloseMobile?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const bootstrapQuery = useBootstrap();
  const meQuery = useAuthMe();
  const switchWorkspace = useSwitchWorkspace();
  const [createOpen, setCreateOpen] = React.useState(false);

  const workspaces = meQuery.data?.workspaces ?? [];
  const activeWs =
    workspaces.find((w) => w.id === meQuery.data?.activeWorkspaceId) ??
    bootstrapQuery.data?.workspace;
  const showSwitcher = Boolean(meQuery.data?.signedIn || workspaces.length > 1);

  if (!showSwitcher) {
    return (
      <AppLink
        to="/new"
        onClick={onCloseMobile}
        className="desktop-no-drag flex min-w-0 items-center gap-2 text-label font-semibold tracking-[-0.02em] text-foreground outline-none hover:opacity-90"
      >
        <Ton618Mark size={18} />
        <span className="truncate">ton618</span>
      </AppLink>
    );
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Pressable
              type="button"
              aria-label="Switch workspace"
              className="desktop-no-drag flex min-w-0 cursor-pointer items-center gap-2 rounded-md px-1 py-1 text-left text-label font-semibold tracking-[-0.02em] text-foreground transition-colors outline-none hover:bg-secondary aria-expanded:bg-secondary"
            />
          }
        >
          <Ton618Mark size={18} className="shrink-0" />
          <span className="truncate">{activeWs?.name || "ton618"}</span>
          <ChevronsUpDown className="size-3 shrink-0 text-muted-foreground-3" />
        </DropdownMenuTrigger>
        <DropdownMenuContent side="bottom" align="start" className="w-60">
          <DropdownMenuLabel>Workspaces</DropdownMenuLabel>
          {workspaces.map((ws) => {
            const isActive = ws.id === activeWs?.id;
            return (
              <DropdownMenuItem
                key={ws.id}
                onClick={() => {
                  if (isActive) return;
                  switchWorkspace.mutate(ws.id, {
                    onSuccess: () => {
                      toast.success(`Switched to ${ws.name}`);
                      nav.push("/new");
                      onCloseMobile?.();
                    },
                    onError: (err) => toast.error(err.message),
                  });
                }}
              >
                <Building2 className="size-3.5 text-muted-foreground-2" />
                <span className="min-w-0 flex-1 truncate">{ws.name}</span>
                {ws.kind === "team" && (
                  <span className="text-[10px] text-muted-foreground-2">
                    Team
                  </span>
                )}
                {isActive && <Check className="size-3.5 text-foreground" />}
              </DropdownMenuItem>
            );
          })}
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={() => setCreateOpen(true)}>
            <Plus className="size-3.5" />
            Create workspace…
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              nav.push("/settings/workspace");
              onCloseMobile?.();
            }}
          >
            <Users className="size-3.5" />
            Workspace &amp; Members
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <CreateWorkspaceDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => {
          nav.push("/new");
          onCloseMobile?.();
        }}
      />
    </>
  );
}
