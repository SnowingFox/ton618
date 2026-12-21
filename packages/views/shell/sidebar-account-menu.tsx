import * as React from "react";
import {
  AppWindow,
  ArrowDownCircle,
  BookOpen,
  Bug,
  Building2,
  Check,
  CircleHelp,
  Contrast,
  Gauge,
  ListChecks,
  LogOut,
  Monitor,
  Moon,
  Plus,
  RefreshCw,
  Repeat2,
  Settings,
  ShieldCheck,
  Sparkles,
  Sun,
} from "lucide-react";
import {
  DEFAULT_RELEASE_REPO,
  useAuthMe,
  useBootstrap,
  useCreateWorkspace,
  useHealth,
  useLogout,
  usePlatform,
  useSwitchWorkspace,
  useThemeStore,
  useUpdatePreferences,
  useUpdaterStore,
  type ThemeMode,
  useDesktopDownloadInfo,
} from "@ton618/core";
import { Pressable,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  Input,
  MagpieLogo,
  Ton618Mark,
  cn,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { openSetupChecklist, useSetupState } from "../setup/use-setup-state";

export const DOCS_URL = "https://docs-ton618.ai-skills.sh/docs";
export const REPORT_PROBLEM_URL = `https://github.com/${DEFAULT_RELEASE_REPO}/issues/new`;
export const RELEASE_NOTES_URL = `https://github.com/${DEFAULT_RELEASE_REPO}/releases`;

/** "Finish setting up" shows while the person has not finished onboarding (signed-in mode). */
export function needsSetup(me: { signedIn?: boolean; onboardedAt?: string } | undefined): boolean {
  return Boolean(me?.signedIn && !me.onboardedAt);
}

/**
 * Try the desktop app through its URL scheme; when nothing handles it (no app installed), the
 * page stays visible, so after a short wait open the download page instead.
 */
export function openDesktopApp(downloadPageUrl?: string): void {
  if (typeof window === "undefined") return;
  let left = false;
  const onHide = () => {
    if (document.visibilityState === "hidden") left = true;
  };
  document.addEventListener("visibilitychange", onHide);
  window.addEventListener("blur", onHide);
  window.location.href = "ton618://open";
  window.setTimeout(() => {
    document.removeEventListener("visibilitychange", onHide);
    window.removeEventListener("blur", onHide);
    if (!left && document.visibilityState === "visible" && downloadPageUrl) window.open(downloadPageUrl, "_blank", "noopener");
  }, 1200);
}

export interface AccountStatus {
  online: boolean;
  connecting: boolean;
  text: string;
  title: string;
  hasMagpie: boolean;
}

/**
 * The sidebar's account button and menu (TON-170, Capy ref-22/26). The button is the avatar in a
 * 28px rounded square with a tiny online dot; the menu opens upward with Finish setting up (until
 * onboarded), Settings ⌘,, Usage, Open desktop app (web), Appearance ›, Support ›, a separator,
 * Switch workspace › and Log out in the muted destructive tone. Operators also see Admin; a ready
 * desktop update shows on top.
 */
export function SidebarAccountMenu({
  status,
  isAdmin,
  onCloseMobile,
}: {
  status: AccountStatus;
  isAdmin: boolean;
  onCloseMobile?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const platform = usePlatform();
  const bootstrapQuery = useBootstrap();
  const meQuery = useAuthMe();
  const me = meQuery.data;
  const logout = useLogout();
  const switchWorkspace = useSwitchWorkspace();
  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const updatePrefs = useUpdatePreferences();
  const updateStatus = useUpdaterStore((s) => s.status);
  const installUpdate = useUpdaterStore((s) => s.installUpdate);
  const health = useHealth({ staleTime: 5 * 60_000 });
  const [createOpen, setCreateOpen] = React.useState(false);
  const [failedAvatarUrl, setFailedAvatarUrl] = React.useState<string | null>(null);
  const setup = useSetupState();
  const setupLeft = setup.progress.ready ? setup.progress.total - setup.progress.done : 0;

  const bootUser = bootstrapQuery.data?.user;
  const user =
    me?.signedIn || me?.githubLogin
      ? {
          ...bootUser,
          name: me.name || me.githubLogin || bootUser?.name,
          avatarUrl: me.avatarUrl || bootUser?.avatarUrl,
          email: me.email || bootUser?.email,
        }
      : bootUser;
  const accountName = user?.name ?? "Local user";
  const workspaces = me?.workspaces ?? [];
  const activeWs = workspaces.find((w) => w.id === me?.activeWorkspaceId) ?? bootstrapQuery.data?.workspace;
  const version = platform.appVersion ?? health.data?.version;
  const updateReady = platform.isDesktop && updateStatus.state === "downloaded";

  const go = (to: string) => {
    nav.push(to);
    onCloseMobile?.();
  };
  const applyTheme = (mode: ThemeMode) => {
    setThemeMode(mode);
    updatePrefs.mutate({ themeMode: mode });
  };
  const desktopDownload = useDesktopDownloadInfo();
  const external = (url: string) => {
    window.open(url, "_blank", "noopener");
    onCloseMobile?.();
  };

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Pressable
              type="button"
              aria-label={`Account menu, ${accountName}, ${status.text}`}
              title={`${accountName} · ${status.title}`}
              data-slot="sidebar-account-trigger"
              className="relative inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-[6px] outline-none transition-colors duration-100 hover:bg-secondary focus-visible:ring-2 focus-visible:ring-ring/25 aria-expanded:bg-row-active"
            />
          }
        >
          {user?.avatarUrl && failedAvatarUrl !== user.avatarUrl ? (
            <img
              src={user.avatarUrl}
              alt=""
              referrerPolicy="no-referrer"
              onError={() => setFailedAvatarUrl(user.avatarUrl ?? null)}
              className="size-7 rounded-[5px] object-cover"
            />
          ) : (
            // Flat fallback (owner follow-up 2): the ton618 mark on a hairline square.
            <span className="grid size-7 place-items-center rounded-[5px] border-[0.5px] border-border-2 bg-card text-foreground/80">
              <Ton618Mark size={16} />
            </span>
          )}
          <span
            aria-hidden="true"
            data-slot="sidebar-account-dot"
            className={cn(
              "absolute right-0 bottom-0 size-2 rounded-full ring-2 ring-chrome",
              status.online
                ? "bg-success"
                : status.connecting
                  ? "animate-pulse bg-muted-foreground-2 motion-reduce:animate-none"
                  : "bg-muted-foreground-3",
            )}
          />
          {updateReady && (
            <span aria-label="Update ready" className="absolute top-0 right-0 size-1.5 rounded-full bg-foreground/70 ring-2 ring-chrome" />
          )}
        </DropdownMenuTrigger>
        <DropdownMenuContent side="top" align="start" sideOffset={6} className="w-60" data-slot="sidebar-account-menu">
          {updateReady && (
            <DropdownMenuItem
              onClick={() => {
                onCloseMobile?.();
                void installUpdate();
              }}
            >
              <RefreshCw />
              <span className="min-w-0 flex-1 truncate">Restart to update</span>
              <DropdownMenuShortcut>v{updateStatus.version}</DropdownMenuShortcut>
            </DropdownMenuItem>
          )}
          {needsSetup(me) ? (
            <DropdownMenuItem onClick={() => go("/onboarding")}>
              <ListChecks />
              <span>Finish setting up</span>
            </DropdownMenuItem>
          ) : setupLeft > 0 ? (
            // TON-196: the same steps as the sidebar card; reopens it if it was closed. The card
            // lives in this sidebar, so on phones the sidebar stays open to show it.
            <DropdownMenuItem onClick={() => openSetupChecklist()}>
              <ListChecks />
              <span className="min-w-0 flex-1 truncate">Finish setting up</span>
              <DropdownMenuShortcut className="tabular-nums">
                {setup.progress.done} of {setup.progress.total}
              </DropdownMenuShortcut>
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuItem onClick={() => go("/settings/general")}>
            <Settings />
            <span>Settings</span>
            <DropdownMenuShortcut>⌘,</DropdownMenuShortcut>
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => go("/settings/usage")}>
            <Gauge />
            <span>Usage</span>
          </DropdownMenuItem>
          {!platform.isDesktop && (
            <DropdownMenuItem
              onClick={() => {
                onCloseMobile?.();
                openDesktopApp(desktopDownload.data?.pageUrl);
              }}
            >
              <AppWindow />
              <span>Open desktop app</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <Contrast />
              <span className="flex-1">Appearance</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-44">
              <DropdownMenuRadioGroup value={themeMode} onValueChange={(v) => applyTheme(v as ThemeMode)}>
                <DropdownMenuRadioItem value="light">
                  <Sun />
                  Light
                </DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="dark">
                  <Moon />
                  Dark
                </DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="system">
                  <Monitor />
                  System
                </DropdownMenuRadioItem>
              </DropdownMenuRadioGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <CircleHelp />
              <span className="flex-1">Support</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-52">
              <DropdownMenuItem onClick={() => external(DOCS_URL)}>
                <BookOpen />
                <span>Docs</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => external(REPORT_PROBLEM_URL)}>
                <Bug />
                <span>Report a problem</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => external(RELEASE_NOTES_URL)}>
                <Sparkles />
                <span className="flex-1">What’s new</span>
                {version && <DropdownMenuShortcut>v{version}</DropdownMenuShortcut>}
              </DropdownMenuItem>
              {platform.isDesktop && (
                <DropdownMenuItem onClick={() => go("/settings/updates")}>
                  <ArrowDownCircle />
                  <span>Check for updates</span>
                </DropdownMenuItem>
              )}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          {isAdmin && (
            <DropdownMenuItem onClick={() => go("/admin/overview")}>
              <ShieldCheck />
              <span>Admin</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <Repeat2 />
              <span className="min-w-0 flex-1 truncate">Switch workspace</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-60">
              {workspaces.length === 0 && activeWs && (
                <DropdownMenuItem disabled>
                  <Building2 />
                  <span className="min-w-0 flex-1 truncate">{activeWs.name}</span>
                  <Check className="size-3.5 text-foreground" />
                </DropdownMenuItem>
              )}
              {workspaces.map((ws) => {
                const active = ws.id === activeWs?.id;
                return (
                  <DropdownMenuItem
                    key={ws.id}
                    onClick={() => {
                      if (active) return;
                      switchWorkspace.mutate(ws.id, {
                        onSuccess: () => {
                          toast.success(`Switched to ${ws.name}`);
                          go("/new");
                        },
                        onError: (err) => toast.error(err.message),
                      });
                    }}
                  >
                    <Building2 />
                    <span className="min-w-0 flex-1 truncate">{ws.name}</span>
                    {active && <Check className="size-3.5 text-foreground" />}
                  </DropdownMenuItem>
                );
              })}
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={() => setCreateOpen(true)}>
                <Plus />
                <span>New workspace</span>
              </DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          {me?.signedIn && (
            <DropdownMenuItem
              variant="destructive"
              onClick={() =>
                logout.mutate(undefined, {
                  onSettled: () => {
                    onCloseMobile?.();
                    window.location.assign("/signin");
                  },
                })
              }
            >
              <LogOut />
              <span>Log out</span>
            </DropdownMenuItem>
          )}
          {status.hasMagpie && (
            <div role="presentation" className="flex items-center gap-1 px-2 pt-1 pb-0.5 text-micro text-muted-foreground-3">
              <MagpieLogo size={9} /> Magpie connected
            </div>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <CreateWorkspaceDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={() => go("/new")} />
    </>
  );
}

/** "New workspace": name + team/personal; switches to it once created. Shared with the header. */
export function CreateWorkspaceDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated?: () => void;
}): React.JSX.Element {
  const createWorkspace = useCreateWorkspace();
  const switchWorkspace = useSwitchWorkspace();
  const [name, setName] = React.useState("");
  const [kind, setKind] = React.useState<"team" | "personal">("team");

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) return;
    createWorkspace.mutate(
      { name: trimmed, kind },
      {
        onSuccess: (created) => {
          onOpenChange(false);
          setName("");
          switchWorkspace.mutate(created.id, {
            onSuccess: () => {
              toast.success(`Switched to ${created.name}`);
              onCreated?.();
            },
          });
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[380px]">
        <DialogHeader>
          <DialogTitle className="text-[14px]">New workspace</DialogTitle>
          <DialogDescription className="text-[12.5px]">
            Separate repositories, Cloud, billing, and team members.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-3">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Acme Engineering" autoFocus />
          <div className="grid grid-cols-2 gap-2">
            {(["team", "personal"] as const).map((k) => (
              <Pressable
                key={k}
                type="button"
                onClick={() => setKind(k)}
                className={cn(
                  "cursor-pointer rounded-md border-[0.5px] px-3 py-2 text-left text-caption transition-colors",
                  kind === k
                    ? "border-foreground bg-secondary text-foreground"
                    : "border-border-2 bg-card text-muted-foreground-1 hover:text-foreground",
                )}
              >
                <div className="font-medium capitalize">{k}</div>
                <div className="text-micro text-muted-foreground-2">
                  {k === "team" ? "Shared threads & invites" : "Just for you"}
                </div>
              </Pressable>
            ))}
          </div>
          <DialogFooter className="gap-2">
            <Button type="button" variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="outline" size="sm" disabled={createWorkspace.isPending || !name.trim()}>
              {createWorkspace.isPending ? "Creating…" : "Create"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
