import * as React from "react";
import { Plug, Plus, Trash2 } from "lucide-react";
import {
  useCreateMcpServer,
  useDeleteMcpServer,
  useMcpServers,
  type MCPServerScope,
  type MCPTransport,
} from "@ton618/core";
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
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
  toast,
} from "@ton618/ui";

export function McpSettings(): React.JSX.Element {
  const mcpQuery = useMcpServers();
  const createMcp = useCreateMcpServer();
  const deleteMcp = useDeleteMcpServer();

  const [addOpen, setAddOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [transport, setTransport] = React.useState<MCPTransport>("stdio");
  const [scope, setScope] = React.useState<MCPServerScope>("workspace");
  const [command, setCommand] = React.useState("");
  const [argsText, setArgsText] = React.useState("");
  const [url, setUrl] = React.useState("");

  const servers = mcpQuery.data ?? [];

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
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
            Instructions & MCP
          </h1>
          <p className="text-caption text-muted-foreground-2">
            Manage Model Context Protocol servers exposed to Claude Code, Codex,
            and OpenCode sessions.
          </p>
        </div>

        <Button size="sm" onClick={() => setAddOpen(true)}>
          <Plus className="size-3.5" />
          <span>Add MCP Server</span>
        </Button>
      </div>

      <SettingsSection title="MCP Servers">
        <SettingsCard>
          {servers.length === 0 ? (
            <div className="px-4 py-10 text-center text-caption text-muted-foreground-2">
              No MCP servers registered. Add a stdio command or remote HTTP/SSE
              endpoint.
            </div>
          ) : (
            servers.map((srv) => (
              <SettingsRow
                key={srv.id}
                icon={<Plug className="size-4" />}
                title={
                  <span className="inline-flex items-center gap-2">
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
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={`Remove ${srv.name}`}
                    onClick={() =>
                      deleteMcp.mutate(srv.id, {
                        onSuccess: () => toast.success(`Removed "${srv.name}"`),
                        onError: (err) => toast.error(err.message),
                      })
                    }
                  >
                    <Trash2 className="size-3.5 text-destructive" />
                  </Button>
                }
              />
            ))
          )}
        </SettingsCard>
      </SettingsSection>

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
                      <SelectItem value="workspace">workspace</SelectItem>
                      <SelectItem value="user">user</SelectItem>
                      <SelectItem value="project">project</SelectItem>
                    </SelectContent>
                  </Select>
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
              <Button type="submit" disabled={createMcp.isPending}>
                {createMcp.isPending ? "Saving…" : "Add Server"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
