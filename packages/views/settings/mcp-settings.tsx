import * as React from "react";
import {
  Check,
  Download,
  FileCode2,
  Plug,
  Plus,
  RefreshCw,
  Sparkles,
  Trash2,
} from "lucide-react";
import {
  useCreateMcpServer,
  useDeleteMcpServer,
  useDeleteWorkspaceSkill,
  useDiscoverLocalSkillsAndMCP,
  useImportMCPServers,
  useImportWorkspaceSkills,
  useMcpServers,
  usePlatform,
  useUpdateWorkspaceSkill,
  ADMIN_ONLY_HINT,
  useCanChangeWorkspaceConfig,
  useWorkspaceSkills,
  type LocalDiscoveryResult,
  type LocalMCPCandidate,
  type LocalSkillCandidate,
  type MCPServerScope,
  type MCPTransport,
} from "@ton618/core";
import { IconButton,  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { AdminOnlyNote } from "../common/admin-only-note";

/** Tooltip on a control a member can see but not use (same copy as the note). */
const ADMIN_ONLY_TITLE = ADMIN_ONLY_HINT;
import { SettingsPageHeader } from "./settings-page-header";

/** Personal MCP rows run only in their owner's turns; everything else is shared config. */
function isPersonalScope(scope: string | undefined): boolean {
  return scope === "personal" || scope === "user";
}

function sourceLabel(source?: string): string {
  switch (source) {
    case "claude-code":
      return "claude-code";
    case "codex":
      return "codex";
    case "agents":
      return "agents";
    default:
      return source || "custom";
  }
}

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

export function McpSettings(): React.JSX.Element {
  const platform = usePlatform();
  const mcpQuery = useMcpServers();
  const createMcp = useCreateMcpServer();
  const deleteMcp = useDeleteMcpServer();

  const skillsQuery = useWorkspaceSkills();
  const discoverLocal = useDiscoverLocalSkillsAndMCP();
  const importSkills = useImportWorkspaceSkills();
  const updateSkill = useUpdateWorkspaceSkill();
  const deleteSkill = useDeleteWorkspaceSkill();
  const importMcps = useImportMCPServers();
  // TON-126: shared skills and MCP servers run in every member's turns; members add personal ones.
  const { canChange: canShare } = useCanChangeWorkspaceConfig();

  // Add MCP dialog state
  const [addOpen, setAddOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [transport, setTransport] = React.useState<MCPTransport>("stdio");
  const [scope, setScope] = React.useState<MCPServerScope>("personal");
  const [command, setCommand] = React.useState("");
  const [argsText, setArgsText] = React.useState("");
  const [url, setUrl] = React.useState("");

  // Local import dialog state
  const [importOpen, setImportOpen] = React.useState(false);
  const [discovery, setDiscovery] = React.useState<LocalDiscoveryResult | null>(null);
  const [importScope, setImportScope] = React.useState<"workspace" | "personal">(
    "personal",
  );
  // Admins default to sharing, as before; members can only add to their personal library.
  React.useEffect(() => {
    setScope(canShare ? "workspace" : "personal");
    setImportScope(canShare ? "workspace" : "personal");
  }, [canShare]);
  const [selectedSkills, setSelectedSkills] = React.useState<Record<string, boolean>>({});
  const [selectedMcps, setSelectedMcps] = React.useState<Record<string, boolean>>({});

  const servers = mcpQuery.data ?? [];
  const skills = skillsQuery.data ?? [];

  const existingSkillNames = React.useMemo(
    () => new Set(skills.map((s) => s.name.toLowerCase())),
    [skills],
  );
  const existingMcpNames = React.useMemo(
    () => new Set(servers.map((s) => s.name.toLowerCase())),
    [servers],
  );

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
        setDiscovery({
          desktopRequired: !platform.isDesktop,
          skills: [],
          mcpServers: [],
        });
      },
    });
  }, [discoverLocal, platform.isDesktop]);

  const handleOpenImport = () => {
    setImportOpen(true);
    runScan();
  };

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
      setImportOpen(false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Import failed");
    }
  };

  const handleAdd = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      toast.error("Server name is required.");
      return;
    }
    if (transport === "stdio" && !command.trim()) {
      toast.error("Command is required for stdio MCP servers.");
      return;
    }
    if (transport !== "stdio" && !url.trim()) {
      toast.error("URL is required for HTTP/SSE MCP servers.");
      return;
    }

    const args = argsText
      .split(/\s+/)
      .map((s) => s.trim())
      .filter(Boolean);

    createMcp.mutate(
      {
        name: name.trim(),
        transport,
        scope,
        command: transport === "stdio" ? command.trim() : undefined,
        args: transport === "stdio" && args.length > 0 ? args : undefined,
        url: transport !== "stdio" ? url.trim() : undefined,
        enabled: true,
      },
      {
        onSuccess: (created) => {
          toast.success(`Added MCP server "${created.name}"`);
          setName("");
          setCommand("");
          setArgsText("");
          setUrl("");
          setAddOpen(false);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="Instructions & MCP"
        description="Manage shared Skills and Model Context Protocol servers exposed to Claude Code, Codex, and OpenCode sessions."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={handleOpenImport}>
              <Download className="size-3.5" />
              <span>Import local</span>
            </Button>
            <Button variant="outline" size="sm" onClick={() => setAddOpen(true)}>
              <Plus className="size-3.5" />
              <span>Add MCP Server</span>
            </Button>
          </>
        }
      />

      {/* Shared Skills & Local Import */}
      <SettingsSection
        title="Shared Skills & Local Import"
        description="Enabled skills automatically sync to Cloud sandboxes on turn start."
        action={
          <div className="flex items-center gap-2">
            {discovery?.desktopRequired && (
              <Badge variant="secondary">Desktop only</Badge>
            )}
            <Button variant="outline" size="xs" onClick={handleOpenImport}>
              <Sparkles className="size-3.5" />
              <span>Import from Claude Code / Codex / ~/.agents</span>
            </Button>
          </div>
        }
      >
        <SettingsCard>
          {skillsQuery.isLoading ? (
            <ListSkeleton count={2} />
          ) : skills.length === 0 ? (
            <div className="flex flex-col items-center gap-2.5 px-4 py-9 text-center">
              <FileCode2 className="size-5 text-muted-foreground-3" />
              <div className="flex flex-col gap-0.5">
                <p className="text-caption font-medium text-foreground">
                  No skills imported yet
                </p>
                <p className="max-w-md text-caption text-muted-foreground-2">
                  Import skills and MCP configs from{" "}
                  <code className="font-mono text-foreground">~/.claude</code>,{" "}
                  <code className="font-mono text-foreground">~/.codex</code>, or{" "}
                  <code className="font-mono text-foreground">~/.agents</code> to share
                  them across your workspace and Cloud sandboxes.
                </p>
              </div>
              <Button variant="outline" size="xs" onClick={handleOpenImport}>
                <Download className="size-3.5" />
                <span>Import from Claude Code / Codex / ~/.agents</span>
              </Button>
            </div>
          ) : (
            skills.map((skill) => {
              const locked = skill.scope === "workspace" && !canShare;
              return (
              <SettingsRow
                key={skill.id}
                icon={<Sparkles className="size-4" />}
                title={
                  <span className="inline-flex flex-wrap items-center gap-1.5">
                    <span>{skill.name}</span>
                    {skill.source && (
                      <Badge variant="outline" className="font-mono text-[10px]">
                        {sourceLabel(skill.source)}
                      </Badge>
                    )}
                    <Badge variant="secondary">
                      {skill.scope === "workspace" ? "Workspace" : "Personal"}
                    </Badge>
                  </span>
                }
                description={
                  skill.description ? (
                    <span className="line-clamp-2">{skill.description}</span>
                  ) : (
                    <span className="text-muted-foreground-3">
                      Synced to Cloud sandboxes on turn start
                    </span>
                  )
                }
                control={
                  <div className="flex items-center gap-2">
                    <Switch
                      size="sm"
                      checked={skill.enabled}
                      aria-label={`Toggle ${skill.name}`}
                      title={locked ? ADMIN_ONLY_TITLE : undefined}
                      disabled={locked || updateSkill.isPending}
                      onCheckedChange={(checked) => {
                        const next = Boolean(checked);
                        updateSkill.mutate(
                          { id: skill.id, input: { enabled: next } },
                          {
                            onSuccess: () =>
                              toast.success(
                                `${next ? "Enabled" : "Disabled"} skill "${skill.name}"`,
                              ),
                            onError: (err) => toast.error(err.message),
                          },
                        );
                      }}
                    />
                    {!locked && (
                      <IconButton
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        label={`Delete ${skill.name}`}
                        disabled={deleteSkill.isPending}
                        onClick={() =>
                          deleteSkill.mutate(skill.id, {
                            onSuccess: () =>
                              toast.success(`Removed skill "${skill.name}"`),
                            onError: (err) => toast.error(err.message),
                          })
                        }
                      >
                        <Trash2 className="size-3.5 text-destructive" />
                      </IconButton>
                    )}
                  </div>
                }
              />
              );
            })
          )}
          {!canShare && skills.some((sk) => sk.scope === "workspace") && (
            <AdminOnlyNote className="px-4 py-2.5" />
          )}
        </SettingsCard>
      </SettingsSection>

      {/* MCP Servers */}
      <SettingsSection title="MCP Servers">
        <SettingsCard>
          {mcpQuery.isLoading ? (
            <ListSkeleton count={2} />
          ) : servers.length === 0 ? (
            <div className="px-4 py-10 text-center text-caption text-muted-foreground-2">
              No MCP servers registered. Add a stdio command, remote HTTP/SSE
              endpoint, or import from local configs.
            </div>
          ) : (
            servers.map((srv) => {
              const locked = !isPersonalScope(srv.scope) && !canShare;
              return (
              <SettingsRow
                key={srv.id}
                icon={<Plug className="size-4" />}
                title={
                  <span className="inline-flex flex-wrap items-center gap-2">
                    <span>{srv.name}</span>
                    <Badge variant="outline" className="font-mono text-[10px]">
                      {srv.transport}
                    </Badge>
                    <Badge variant="secondary">{srv.scope}</Badge>
                  </span>
                }
                description={
                  <span className="font-mono text-micro">
                    {srv.transport === "stdio"
                      ? `${srv.command ?? ""} ${(srv.args ?? []).join(" ")}`.trim()
                      : srv.url}
                  </span>
                }
                control={
                  locked ? undefined : (
                    <IconButton
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      label={`Remove ${srv.name}`}
                      onClick={() =>
                        deleteMcp.mutate(srv.id, {
                          onSuccess: () => toast.success(`Removed "${srv.name}"`),
                          onError: (err) => toast.error(err.message),
                        })
                      }
                    >
                      <Trash2 className="size-3.5 text-destructive" />
                    </IconButton>
                  )
                }
              />
              );
            })
          )}
          {!canShare && servers.some((srv) => !isPersonalScope(srv.scope)) && (
            <AdminOnlyNote className="px-4 py-2.5" />
          )}
        </SettingsCard>
      </SettingsSection>

      {/* Repository Instructions */}
      <SettingsSection
        title="Repository Instructions"
        description="Harnesses automatically pick up CLAUDE.md and AGENTS.md from the active project working directory."
      >
        <SettingsCard>
          <SettingsRow
            title="Instruction file precedence"
            description="Project-level CLAUDE.md / AGENTS.md overrides global user instructions."
            control={<Badge variant="secondary">Automatic</Badge>}
          />
        </SettingsCard>
      </SettingsSection>

      {/* Local Skills & MCP Import Dialog */}
      <Dialog open={importOpen} onOpenChange={setImportOpen}>
        <DialogContent className="sm:max-w-xl">
          <div className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>Import Local Skills &amp; MCP</DialogTitle>
              <DialogDescription>
                Scan ~/.claude, ~/.codex, and ~/.agents on this device and sync selected
                items into TON 618.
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
                    Local filesystem scan unavailable in Web
                  </span>
                  <Badge variant="secondary">Desktop only</Badge>
                </div>
                <p className="text-caption leading-relaxed text-muted-foreground-2">
                  Open this workspace in TON 618 Desktop to scan{" "}
                  <code className="font-mono text-foreground">~/.claude</code>,{" "}
                  <code className="font-mono text-foreground">~/.codex</code>, and{" "}
                  <code className="font-mono text-foreground">~/.agents</code> and import
                  your local skills and MCP servers. Once imported, they sync automatically
                  to every Cloud sandbox.
                </p>
              </div>
            ) : totalDiscovered === 0 ? (
              <div className="flex flex-col items-center gap-2 rounded-md border-[0.5px] border-border-1 bg-section px-4 py-8 text-center">
                <Sparkles className="size-5 text-muted-foreground-3" />
                <p className="text-label font-medium text-foreground">
                  No local skills or MCP servers detected
                </p>
                <p className="text-caption text-muted-foreground-2">
                  Checked ~/.claude/skills, ~/.codex/skills, ~/.agents/skills, and local
                  Claude/Codex MCP configs.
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
                        { id: "workspace" as const, label: "Workspace (shared)" },
                        { id: "personal" as const, label: "Personal" },
                      ] as const
                    ).map((opt) => {
                      const off = opt.id === "workspace" && !canShare;
                      return (
                        <Button variant="ghost"
                          key={opt.id}
                          type="button"
                          disabled={off}
                          title={off ? ADMIN_ONLY_TITLE : undefined}
                          onClick={() => setImportScope(opt.id)}
                          className={cn(
                            "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-micro font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50",
                            importScope === opt.id
                              ? "bg-card text-foreground shadow-plate"
                              : "text-muted-foreground-1 hover:text-foreground",
                          )}
                        >
                          {opt.label}
                        </Button>
                      );
                    })}
                  </div>

                  <div className="flex items-center gap-2 text-micro">
                    <Button variant="ghost"
                      type="button"
                      onClick={() => setAllSelected(true)}
                      className="cursor-pointer font-medium text-muted-foreground-1 hover:text-foreground"
                    >
                      Select all
                    </Button>
                    <span className="text-border-3">·</span>
                    <Button variant="ghost"
                      type="button"
                      onClick={() => setAllSelected(false)}
                      className="cursor-pointer font-medium text-muted-foreground-1 hover:text-foreground"
                    >
                      None
                    </Button>
                    <IconButton
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      label="Rescan"
                      onClick={runScan}
                    >
                      <RefreshCw className="size-3" />
                    </IconButton>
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
                              <Input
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
                              <Input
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

                <p className="text-micro text-muted-foreground-2">
                  Enabled skills and MCP servers automatically sync to Cloud sandboxes on
                  turn start.
                </p>
              </div>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="ghost"
                onClick={() => setImportOpen(false)}
              >
                Close
              </Button>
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

      {/* Add MCP Server Dialog */}
      <Dialog open={addOpen} onOpenChange={setAddOpen}>
        <DialogContent className="sm:max-w-lg">
          <form onSubmit={handleAdd} className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>Add MCP Server</DialogTitle>
              <DialogDescription>
                Register a Model Context Protocol server for agent tool access.
              </DialogDescription>
            </DialogHeader>

            <div className="flex flex-col gap-3">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="mcp-name">Server Name</Label>
                <Input
                  id="mcp-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="filesystem / github / linear"
                  required
                />
              </div>

              <div className="grid grid-cols-2 gap-3">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="mcp-transport">Transport</Label>
                  <Select
                    value={transport}
                    onValueChange={(v) => {
                      if (v) setTransport(v as MCPTransport);
                    }}
                  >
                    <SelectTrigger id="mcp-transport" className="w-full">
                      <SelectValue>{transport}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="stdio">stdio</SelectItem>
                      <SelectItem value="streamable_http">
                        streamable_http
                      </SelectItem>
                      <SelectItem value="http">http</SelectItem>
                      <SelectItem value="sse">sse</SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="mcp-scope">Scope</Label>
                  <Select
                    value={scope}
                    onValueChange={(v) => {
                      if (v) setScope(v as MCPServerScope);
                    }}
                  >
                    <SelectTrigger id="mcp-scope" className="w-full">
                      <SelectValue>{scope}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="workspace" disabled={!canShare}>workspace</SelectItem>
                      <SelectItem value="personal">personal</SelectItem>
                      <SelectItem value="user">user</SelectItem>
                      <SelectItem value="project" disabled={!canShare}>project</SelectItem>
                    </SelectContent>
                  </Select>
                  {!canShare && <AdminOnlyNote className="text-micro" />}
                </div>
              </div>

              {transport === "stdio" ? (
                <>
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="mcp-cmd">Command</Label>
                    <Input
                      id="mcp-cmd"
                      value={command}
                      onChange={(e) => setCommand(e.target.value)}
                      placeholder="npx"
                      className="font-mono"
                      required
                    />
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="mcp-args">Arguments (space-separated)</Label>
                    <Input
                      id="mcp-args"
                      value={argsText}
                      onChange={(e) => setArgsText(e.target.value)}
                      placeholder="-y @modelcontextprotocol/server-github"
                      className="font-mono"
                    />
                  </div>
                </>
              ) : (
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="mcp-url">Endpoint URL</Label>
                  <Input
                    id="mcp-url"
                    value={url}
                    onChange={(e) => setUrl(e.target.value)}
                    placeholder="https://mcp.example.com/sse"
                    className="font-mono"
                    required
                  />
                </div>
              )}
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="ghost"
                onClick={() => setAddOpen(false)}
              >
                Cancel
              </Button>
              <Button variant="plate" type="submit" disabled={createMcp.isPending}>
                {createMcp.isPending ? "Saving…" : "Add Server"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ListSkeleton({ count }: { count: number }): React.JSX.Element {
  return (
    <div className="divide-y-[0.5px] divide-border-1" aria-hidden="true">
      {Array.from({ length: count }, (_, idx) => (
        <div
          key={idx}
          className="flex items-center justify-between gap-4 px-4 py-3"
        >
          <div className="flex items-start gap-2.5">
            <Skeleton className="mt-0.5 size-4 rounded-sm" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-36 rounded-[3px]" />
              <Skeleton className="h-3 w-64 rounded-[3px]" />
            </div>
          </div>
          <Skeleton className="h-5 w-14 rounded-full" />
        </div>
      ))}
    </div>
  );
}
