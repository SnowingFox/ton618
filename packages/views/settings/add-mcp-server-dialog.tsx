import * as React from "react";
import { useCanChangeWorkspaceConfig, useCreateMcpServer, type MCPServerScope, type MCPTransport } from "@ton618/core";
import {
  Button, Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle, Input, Label, Select, SelectContent, SelectItem,
  SelectTrigger, SelectValue, toast,
} from "@ton618/ui";
import { AdminOnlyNote } from "../common/admin-only-note";

export function AddMcpServerDialog({ open: addOpen, onOpenChange: setAddOpen }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const createMcp = useCreateMcpServer();
  const { canChange: canShare } = useCanChangeWorkspaceConfig();
  const [name, setName] = React.useState("");
  const [transport, setTransport] = React.useState<MCPTransport>("stdio");
  const [scope, setScope] = React.useState<MCPServerScope>("personal");
  // Admins share by default; members can only add to their own.
  React.useEffect(() => setScope(canShare ? "workspace" : "personal"), [canShare]);
  const [command, setCommand] = React.useState("");
  const [argsText, setArgsText] = React.useState("");
  const [url, setUrl] = React.useState("");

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
    <Dialog open={addOpen} onOpenChange={setAddOpen}>
      <DialogContent className="sm:max-w-lg">
        <form onSubmit={handleAdd} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Add server</DialogTitle>
          </DialogHeader>

          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="mcp-name">Name</Label>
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
                  <Label htmlFor="mcp-args">Arguments</Label>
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
                <Label htmlFor="mcp-url">Address</Label>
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
            <Button variant="primary" size="sm" type="submit" disabled={createMcp.isPending}>
              {createMcp.isPending ? "Saving…" : "Add"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
