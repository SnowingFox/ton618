import * as React from "react";
import { Check, Plug, RefreshCw, Sparkles } from "lucide-react";
import {
  ADMIN_ONLY_HINT,
  useCanChangeWorkspaceConfig,
  useDiscoverLocalSkillsAndMCP,
  useImportMCPServers,
  useImportWorkspaceSkills,
  useMcpServers,
  usePlatform,
  useWorkspaceSkills,
  type LocalDiscoveryResult,
  type LocalMCPCandidate,
  type LocalSkillCandidate,
} from "@ton618/core";
import {
  Badge, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DotGridLoader, Pressable,
  Skeleton, cn, toast,
} from "@ton618/ui";

function sourceHeading(source: string): string {
  switch (source) {
    case "claude-code":
      return "Claude Code (~/.claude)";
    case "codex":
      return "Codex (~/.codex)";
    case "agents":
      return "Agents (~/.agents)";
    default:
      return source || "Local";
  }
}

/** Skills and MCP servers from the agents' own folders on this computer. Both Instructions and MCP open it. */
export function ImportLocalDialog({ open, onOpenChange }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const discoverLocal = useDiscoverLocalSkillsAndMCP();
  const importSkills = useImportWorkspaceSkills();
  const importMcps = useImportMCPServers();
  const skills = useWorkspaceSkills().data ?? [];
  const servers = useMcpServers().data ?? [];
  // TON-126: what is shared runs in every member's turns, so members import only for themselves.
  const { canChange: canShare } = useCanChangeWorkspaceConfig();
  const [discovery, setDiscovery] = React.useState<LocalDiscoveryResult | null>(null);
  const [importScope, setImportScope] = React.useState<"workspace" | "personal">("personal");
  React.useEffect(() => setImportScope(canShare ? "workspace" : "personal"), [canShare]);
  const [selectedSkills, setSelectedSkills] = React.useState<Record<string, boolean>>({});
  const [selectedMcps, setSelectedMcps] = React.useState<Record<string, boolean>>({});
  const existingSkillNames = new Set(skills.map((s) => s.name.toLowerCase()));
  const existingMcpNames = new Set(servers.map((s) => s.name.toLowerCase()));

  const runScan = React.useCallback(() => {
    discoverLocal.mutate(undefined, {
      onSuccess: (res) => {
        setDiscovery(res);
        const nextSkills: Record<string, boolean> = {};
        for (const sk of res.skills) {
          nextSkills[`${sk.source}:${sk.name}`] = true;
        }
        const nextMcps: Record<string, boolean> = {};
        for (const srv of res.mcpServers) {
          nextMcps[`${srv.source}:${srv.name}`] = true;
        }
        setSelectedSkills(nextSkills);
        setSelectedMcps(nextMcps);
      },
      onError: (err) => {
        toast.error(err.message);
        setDiscovery({ desktopRequired: !platform.isDesktop,
          skills: [],
          mcpServers: [],
        });
      },
    });
  }, [discoverLocal, platform.isDesktop]);

  // It looks as soon as it opens.
  const scan = React.useRef(runScan);
  scan.current = runScan;
  React.useEffect(() => {
    if (open) scan.current();
  }, [open]);

  const groupedCandidates = React.useMemo(() => {
    if (!discovery) return [];
    const map = new Map<
      string,
      { source: string; skills: LocalSkillCandidate[]; mcps: LocalMCPCandidate[] }
    >();
    const ensure = (source: string) => {
      const key = source || "local";
      let entry = map.get(key);
      if (!entry) {
        entry = { source: key, skills: [], mcps: [] };
        map.set(key, entry);
      }
      return entry;
    };
    for (const sk of discovery.skills) ensure(sk.source).skills.push(sk);
    for (const srv of discovery.mcpServers) ensure(srv.source).mcps.push(srv);
    const order = ["claude-code", "codex", "agents"];
    return Array.from(map.values()).sort((a, b) => {
      const ia = order.indexOf(a.source);
      const ib = order.indexOf(b.source);
      if (ia !== -1 || ib !== -1) {
        return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      }
      return a.source.localeCompare(b.source);
    });
  }, [discovery]);

  const chosenSkills = React.useMemo(
    () =>
      (discovery?.skills ?? []).filter(
        (sk) => selectedSkills[`${sk.source}:${sk.name}`],
      ),
    [discovery, selectedSkills],
  );
  const chosenMcps = React.useMemo(
    () =>
      (discovery?.mcpServers ?? []).filter(
        (srv) => selectedMcps[`${srv.source}:${srv.name}`],
      ),
    [discovery, selectedMcps],
  );
  const totalSelected = chosenSkills.length + chosenMcps.length;
  const totalDiscovered =
    (discovery?.skills.length ?? 0) + (discovery?.mcpServers.length ?? 0);

  const setAllSelected = (value: boolean) => {
    if (!discovery) return;
    const nextSkills: Record<string, boolean> = {};
    for (const sk of discovery.skills) {
      nextSkills[`${sk.source}:${sk.name}`] = value;
    }
    const nextMcps: Record<string, boolean> = {};
    for (const srv of discovery.mcpServers) {
      nextMcps[`${srv.source}:${srv.name}`] = value;
    }
    setSelectedSkills(nextSkills);
    setSelectedMcps(nextMcps);
  };

  const handleImportSubmit = async () => {
    if (totalSelected === 0) return;
    try {
      const [skillsRes, mcpsRes] = await Promise.all([
        chosenSkills.length > 0
          ? importSkills.mutateAsync({ scope: importScope, skills: chosenSkills })
          : Promise.resolve({ imported: 0, skills: [] }),
        chosenMcps.length > 0
          ? importMcps.mutateAsync({ scope: importScope, servers: chosenMcps })
          : Promise.resolve({ imported: 0, servers: [] }),
      ]);
      toast.success(
        `Imported ${skillsRes.imported} skill${skillsRes.imported === 1 ? "" : "s"} and ${mcpsRes.imported} MCP server${mcpsRes.imported === 1 ? "" : "s"}`,
      );
      onOpenChange(false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Import failed");
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <div className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Import</DialogTitle>
            <DialogDescription>
              Skills and MCP servers from ~/.claude, ~/.codex and ~/.agents on this computer.
            </DialogDescription>
          </DialogHeader>

          {discoverLocal.isPending ? (
            <div className="flex flex-col gap-3 rounded-md border-[0.5px] border-border-1 bg-section p-4">
              <div className="flex items-center gap-2 text-caption text-muted-foreground-1">
                <DotGridLoader size={12} label="Scanning local folders" />
                <span className="ton-shimmer">
                  Scanning ~/.claude, ~/.codex, and ~/.agents…
                </span>
              </div>
              <div className="flex flex-col gap-2" aria-hidden="true">
                <Skeleton className="h-9 w-full rounded-md" />
                <Skeleton className="h-9 w-full rounded-md" />
              </div>
            </div>
          ) : discovery?.desktopRequired ? (
            <div className="flex flex-col gap-2.5 rounded-md border-[0.5px] border-border-1 bg-section p-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-label font-medium text-foreground">
                  Not in the browser
                </span>
              </div>
              <p className="text-label text-muted-foreground-2">The desktop app can read your skills and MCP servers. Open it to import them.</p>
            </div>
          ) : totalDiscovered === 0 ? (
            <div className="flex flex-col items-center gap-2 rounded-md border-[0.5px] border-border-1 bg-section px-4 py-8 text-center">
              <Sparkles className="size-5 text-muted-foreground-3" />
              <p className="text-label font-medium text-foreground">
                Nothing found
              </p>
              <Button variant="outline" size="xs" onClick={runScan}>
                <RefreshCw className="size-3.5" />
                <span>Rescan</span>
              </Button>
            </div>
          ) : (
            <div className="flex flex-col gap-3">
              {/* Scope & quick selection controls */}
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border-[0.5px] border-border-1 bg-section px-3 py-2">
                <div className="inline-flex rounded-md bg-secondary p-0.5">
                  {(
                    [
                      { id: "workspace" as const, label: "Everyone" },
                      { id: "personal" as const, label: "Only you" },
                    ] as const
                  ).map((opt) => {
                    const off = opt.id === "workspace" && !canShare;
                    return (
                      <Pressable
                        key={opt.id}
                        type="button"
                        disabled={off}
                        title={off ? ADMIN_ONLY_HINT : undefined}
                        onClick={() => setImportScope(opt.id)}
                        className={cn(
                          "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-micro font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50",
                          importScope === opt.id
                            ? "bg-card text-foreground shadow-plate"
                            : "text-muted-foreground-1 hover:text-foreground",
                        )}
                      >
                        {opt.label}
                      </Pressable>
                    );
                  })}
                </div>

                <div className="flex items-center gap-2 text-micro">
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => setAllSelected(true)}
                  >
                    Select all
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => setAllSelected(false)}
                  >
                    None
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Rescan"
                    onClick={runScan}
                  >
                    <RefreshCw className="size-3" />
                  </Button>
                </div>
              </div>

              {/* Discovered list */}
              <div className="max-h-[300px] divide-y-[0.5px] divide-border-1 overflow-y-auto rounded-md border-[0.5px] border-border-1 bg-card">
                {groupedCandidates.map((group) => (
                  <div key={group.source} className="flex flex-col">
                    <div className="flex items-center justify-between bg-section/80 px-3 py-1.5 text-micro font-medium text-muted-foreground-2">
                      <span>{sourceHeading(group.source)}</span>
                      <span className="font-mono tabular-nums">
                        {group.skills.length + group.mcps.length}
                      </span>
                    </div>
                    <div className="divide-y-[0.5px] divide-border-1">
                      {group.skills.map((sk) => {
                        const key = `${sk.source}:${sk.name}`;
                        const already = existingSkillNames.has(sk.name.toLowerCase());
                        return (
                          <label
                            key={`sk-${key}`}
                            className="flex cursor-pointer items-start gap-2.5 px-3 py-2.5 hover:bg-section/50"
                          >
                            <input
                              type="checkbox"
                              checked={Boolean(selectedSkills[key])}
                              onChange={(e) =>
                                setSelectedSkills((prev) => ({
                                  ...prev,
                                  [key]: e.target.checked,
                                }))
                              }
                              className="mt-0.5 size-3.5 shrink-0 accent-foreground"
                            />
                            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="truncate text-caption font-medium text-foreground">
                                  {sk.name}
                                </span>
                                <Badge variant="outline" className="h-4 px-1.5 font-mono text-[10px]">
                                  SKILL
                                </Badge>
                                {already && (
                                  <span className="inline-flex items-center gap-0.5 text-[10px] text-success">
                                    <Check className="size-2.5" />
                                    <span>Synced</span>
                                  </span>
                                )}
                              </div>
                              {sk.description && (
                                <span className="line-clamp-1 text-micro text-muted-foreground-2">
                                  {sk.description}
                                </span>
                              )}
                            </div>
                          </label>
                        );
                      })}

                      {group.mcps.map((srv) => {
                        const key = `${srv.source}:${srv.name}`;
                        const already = existingMcpNames.has(srv.name.toLowerCase());
                        return (
                          <label
                            key={`mcp-${key}`}
                            className="flex cursor-pointer items-start gap-2.5 px-3 py-2.5 hover:bg-section/50"
                          >
                            <input
                              type="checkbox"
                              checked={Boolean(selectedMcps[key])}
                              onChange={(e) =>
                                setSelectedMcps((prev) => ({
                                  ...prev,
                                  [key]: e.target.checked,
                                }))
                              }
                              className="mt-0.5 size-3.5 shrink-0 accent-foreground"
                            />
                            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <Plug className="size-3 shrink-0 text-muted-foreground-2" />
                                <span className="truncate text-caption font-medium text-foreground">
                                  {srv.name}
                                </span>
                                <Badge variant="secondary" className="h-4 px-1.5 font-mono text-[10px]">
                                  MCP · {srv.transport || "stdio"}
                                </Badge>
                                {already && (
                                  <span className="inline-flex items-center gap-0.5 text-[10px] text-success">
                                    <Check className="size-2.5" />
                                    <span>Installed</span>
                                  </span>
                                )}
                              </div>
                              <span className="truncate font-mono text-micro text-muted-foreground-2">
                                {srv.url ||
                                  `${srv.command ?? ""} ${(srv.args ?? []).join(" ")}`.trim()}
                              </span>
                            </div>
                          </label>
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}

          <DialogFooter>
            {!discovery?.desktopRequired && totalDiscovered > 0 && (
              <Button variant="plate"
                type="button"
                disabled={
                  totalSelected === 0 ||
                  importSkills.isPending ||
                  importMcps.isPending
                }
                onClick={() => void handleImportSubmit()}
              >
                {importSkills.isPending || importMcps.isPending ? (
                  <>
                    <DotGridLoader size={12} label="Importing" />
                    <span>Importing…</span>
                  </>
                ) : (
                  <span>Import selected ({totalSelected})</span>
                )}
              </Button>
            )}
          </DialogFooter>
        </div>
      </DialogContent>
    </Dialog>
  );
}
