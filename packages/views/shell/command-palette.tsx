import * as React from "react";
import {
  ArrowDownCircle,
  Compass,
  FolderKanban,
  Home,
  MessageSquare,
  Monitor,
  Moon,
  Palette,
  Plus,
  Radar,
  RefreshCw,
  Server,
  Settings,
  ShieldCheck,
  Sparkles,
  Sun,
  Target,
  X,
} from "lucide-react";
import {
  canOpenAdmin,
  isOperatorPrincipal,
  useCaptains,
  useMachinesConfig,
  useComposerStore,
  useDiscoverProviders,
  useShellStore,
  useThemeStore,
  useThreads,
  useUpdatePreferences,
  useUpdaterStore,
  useWhoAmI,
  type HarnessId,
  type ThemeMode,
} from "@ton618/core";
import {
  Button,
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
  DialogClose,
  HarnessLogo,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openNewCaptainDialog } from "../captains/captain-dialog-store";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { ADMIN_PAGES } from "../admin/admin-registry";
import { adminPaletteEntries } from "./command-palette-admin";
import { captainRoutePath, useNavigation } from "../navigation";
import { PHONE_SHEET } from "../settings/responsive";
import { filterUserThreads } from "./sidebar-grouping";
import { SIDEBAR_ALL_THREADS_PARAMS } from "./sidebar-params";

export function CommandPalette(): React.JSX.Element {
  const nav = useNavigation();
  const open = useShellStore((s) => s.commandMenuOpen);
  const setOpen = useShellStore((s) => s.setCommandMenuOpen);

  // The sidebar's own list: the same query, so a closed palette never asks the server (TON-360).
  const threadsQuery = useThreads(SIDEBAR_ALL_THREADS_PARAMS);
  const captainsQuery = useCaptains({ enabled: open });
  const captains = (captainsQuery.data ?? []).filter((c) => !c.archived);
  const discoverProviders = useDiscoverProviders();
  const updatePrefs = useUpdatePreferences();
  const whoami = useWhoAmI().data;
  const isAdmin = canOpenAdmin(whoami);
  const isOperator = isOperatorPrincipal(whoami);
  const machinesConfig = useMachinesConfig({ enabled: open && isAdmin && isOperator });
  const [search, setSearch] = React.useState("");
  React.useEffect(() => {
    if (!open) setSearch("");
  }, [open]);
  const adminPages = React.useMemo(
    () =>
      isAdmin
        ? adminPaletteEntries(ADMIN_PAGES, search, {
            machines: Boolean(machinesConfig.data?.enabled),
            operator: isOperator,
          })
        : [],
    [isAdmin, isOperator, search, machinesConfig.data?.enabled],
  );

  const harness = useComposerStore((s) => s.harness);
  const setHarness = useComposerStore((s) => s.setHarness);
  const planMode = useComposerStore((s) => s.planMode);
  const togglePlanMode = useComposerStore((s) => s.togglePlanMode);

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const updateStatus = useUpdaterStore((s) => s.status);
  const checkForUpdates = useUpdaterStore((s) => s.checkForUpdates);
  const installUpdate = useUpdaterStore((s) => s.installUpdate);

  const runAndClose = (fn: () => void) => {
    setOpen(false);
    fn();
  };

  const applyThemeMode = (mode: ThemeMode) => {
    setThemeMode(mode);
    updatePrefs.mutate({ themeMode: mode });
  };

  const selectHarness = (id: HarnessId) => {
    setHarness(id);
    updatePrefs.mutate({ defaultHarness: id });
    toast.success(`Switched harness to ${HARNESS_META[id].label}`);
  };

  // Only the user's own threads: bot sessions (captains, crew) are managed by the bot.
  const threads = filterUserThreads(threadsQuery.data ?? []);

  return (
    <CommandDialog
      open={open}
      onOpenChange={setOpen}
      title="Command Palette"
      description="Jump to threads, switch harnesses, change appearance mode, or navigate."
      className={cn(PHONE_SHEET, "max-sm:bg-popover")}
    >
      <Command className="max-sm:rounded-none max-sm:p-0">
        {/* Phones: full-screen palette with its own title bar + close */}
        <div className="box-content flex h-12 shrink-0 items-center gap-1 px-2 pt-[env(safe-area-inset-top)] sm:hidden">
          <DialogClose
            render={
              <Button type="button" variant="ghost" size="icon-sm" aria-label="Close" />
            }
          >
            <X className="size-4" />
          </DialogClose>
          <span aria-hidden="true" className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
            Search
          </span>
        </div>
        <CommandInput
          placeholder="Type a command or search threads…"
          value={search}
          onValueChange={setSearch}
        />
        <CommandList className="max-h-96 max-sm:max-h-none max-sm:min-h-0 max-sm:flex-1 max-sm:pb-[env(safe-area-inset-bottom)]">
          <CommandEmpty>No matching commands or threads.</CommandEmpty>

          <CommandGroup heading="Quick Actions">
            <CommandItem onSelect={() => runAndClose(() => nav.push("/new"))}>
              <Plus className="size-4 text-muted-foreground-1" />
              <span>New thread</span>
              <CommandShortcut className="pointer-coarse:hidden">⌘N</CommandShortcut>
            </CommandItem>
            <CommandItem onSelect={() => runAndClose(() => openNewCaptainDialog())}>
              <Plus className="size-4 text-muted-foreground-1" />
              <span>New Captain</span>
            </CommandItem>
            <CommandItem onSelect={() => runAndClose(() => togglePlanMode())}>
              <Sparkles className="size-4 text-muted-foreground-1" />
              <span>
                {planMode ? "Disable Plan Mode" : "Enable Plan Mode"}
              </span>
            </CommandItem>
            <CommandItem
              onSelect={() =>
                runAndClose(() => {
                  discoverProviders.mutate(undefined, {
                    onSuccess: (found) =>
                      toast.success(
                        `Discovered ${found.length} provider${found.length === 1 ? "" : "s"}`,
                      ),
                    onError: (err) => toast.error(err.message),
                  });
                })
              }
            >
              <RefreshCw className="size-4 text-muted-foreground-1" />
              <span>Discover Local Providers & Quotas</span>
            </CommandItem>
            <CommandItem
              onSelect={() => runAndClose(() => nav.push("/settings/general"))}
            >
              <Settings className="size-4 text-muted-foreground-1" />
              <span>Open Settings</span>
              <CommandShortcut className="pointer-coarse:hidden">⌘,</CommandShortcut>
            </CommandItem>
            {updateStatus.state === "downloaded" ? (
              <CommandItem
                onSelect={() => runAndClose(() => void installUpdate())}
              >
                <RefreshCw className="size-4 text-success" />
                <span>Restart to Install Update (v{updateStatus.version})</span>
              </CommandItem>
            ) : (
              <CommandItem
                onSelect={() => runAndClose(() => void checkForUpdates())}
              >
                <ArrowDownCircle className="size-4 text-muted-foreground-1" />
                <span>Check for Updates</span>
              </CommandItem>
            )}
          </CommandGroup>

          {threads.length > 0 && (
            <>
              <CommandSeparator />
              <CommandGroup heading="Recent Threads">
                {threads.slice(0, 10).map((t) => (
                  <CommandItem
                    key={t.id}
                    value={`${t.title} ${t.harness} ${t.id}`}
                    onSelect={() =>
                      runAndClose(() => nav.push(`/threads/${t.id}`))
                    }
                  >
                    <HarnessLogo harness={t.harness} size={14} />
                    <span className="truncate">
                      {t.title || "Untitled thread"}
                    </span>
                  </CommandItem>
                ))}
              </CommandGroup>
            </>
          )}

          {captains.length > 0 && (
            <>
              <CommandSeparator />
              <CommandGroup heading="Captains">
                {captains.slice(0, 8).map((c) => (
                  <CommandItem
                    key={c.id}
                    value={`bot captain ${c.title} ${c.id}`}
                    onSelect={() =>
                      runAndClose(() => nav.push(captainRoutePath(c)))
                    }
                  >
                    <CaptainAvatar avatar={c.captainAvatar} name={c.title} seed={c.id} size={16} />
                    <span className="truncate">{c.title || "Captain"}</span>
                    {c.needsYou && (
                      <span className="ml-auto text-micro text-muted-foreground-1">
                        Needs you
                      </span>
                    )}
                  </CommandItem>
                ))}
              </CommandGroup>
            </>
          )}

          <CommandSeparator />

          <CommandGroup heading="Navigation">
            <CommandItem onSelect={() => runAndClose(() => nav.push("/new"))}>
              <Home className="size-4 text-muted-foreground-1" />
              <span>Home</span>
            </CommandItem>
            <CommandItem
              onSelect={() => runAndClose(() => nav.push("/threads"))}
            >
              <MessageSquare className="size-4 text-muted-foreground-1" />
              <span>Threads</span>
            </CommandItem>
            <CommandItem onSelect={() => runAndClose(() => nav.push("/fleet"))}>
              <Radar className="size-4 text-muted-foreground-1" />
              <span>Fleet overview</span>
            </CommandItem>
            <CommandItem
              value="captains outcomes goals metrics automations"
              onSelect={() => runAndClose(() => nav.push("/captains"))}
            >
              <Compass className="size-4 text-muted-foreground-1" />
              <span>Captains</span>
            </CommandItem>
            <CommandItem
              value="outcomes goals metrics budget"
              onSelect={() => runAndClose(() => nav.push("/captains/outcomes"))}
            >
              <Target className="size-4 text-muted-foreground-1" />
              <span>Outcomes</span>
            </CommandItem>
            <CommandItem
              value="devices machines cloud devboxes ssh pair"
              onSelect={() => runAndClose(() => nav.push("/devices"))}
            >
              <Server className="size-4 text-muted-foreground-1" />
              <span>Devices</span>
            </CommandItem>
            <CommandItem
              onSelect={() => runAndClose(() => nav.push("/projects"))}
            >
              <FolderKanban className="size-4 text-muted-foreground-1" />
              <span>Projects</span>
            </CommandItem>
            <CommandItem
              onSelect={() =>
                runAndClose(() => nav.push("/settings/appearance"))
              }
            >
              <Palette className="size-4 text-muted-foreground-1" />
              <span>Appearance Settings</span>
            </CommandItem>
          </CommandGroup>

          {adminPages.length > 0 && (
            <>
              <CommandSeparator />
              <CommandGroup heading="Admin">
                {adminPages.map((page) => (
                  <CommandItem
                    key={page.slug}
                    // adminPaletteEntries already matched the query by whole words; include it so
                    // cmdk's fuzzy filter keeps exactly these rows.
                    value={`admin ${page.title} ${page.keywords.join(" ")} ${search}`}
                    onSelect={() => runAndClose(() => nav.push(page.path))}
                  >
                    <ShieldCheck className="size-4 text-muted-foreground-1" />
                    <span>Admin: {page.title}</span>
                  </CommandItem>
                ))}
              </CommandGroup>
            </>
          )}

          <CommandSeparator />

          <CommandGroup heading="Switch Harness">
            {HARNESS_ORDER.map((id) => (
              <CommandItem
                key={id}
                data-checked={harness === id}
                onSelect={() => runAndClose(() => selectHarness(id))}
              >
                <HarnessLogo harness={id} size={14} />
                <span>{HARNESS_META[id].label}</span>
              </CommandItem>
            ))}
          </CommandGroup>

          <CommandSeparator />

          <CommandGroup heading="Appearance Mode">
            <CommandItem
              data-checked={themeMode === "light"}
              onSelect={() => runAndClose(() => applyThemeMode("light"))}
            >
              <Sun className="size-4 text-muted-foreground-1" />
              <span>Light mode</span>
            </CommandItem>
            <CommandItem
              data-checked={themeMode === "dark"}
              onSelect={() => runAndClose(() => applyThemeMode("dark"))}
            >
              <Moon className="size-4 text-muted-foreground-1" />
              <span>Dark mode</span>
            </CommandItem>
            <CommandItem
              data-checked={themeMode === "system"}
              onSelect={() => runAndClose(() => applyThemeMode("system"))}
            >
              <Monitor className="size-4 text-muted-foreground-1" />
              <span>System mode</span>
            </CommandItem>
          </CommandGroup>
        </CommandList>
      </Command>
    </CommandDialog>
  );
}
