import * as React from "react";
import { Check, Copy, Eye, Pencil, Undo2 } from "lucide-react";
import { registerClientStateResetListener, useBotFile, usePlatform, useSaveBotFile } from "@ton618/core";
import { Button, Markdown, Skeleton, Textarea, cn, copyText, sanitizeSvg, toast } from "@ton618/ui";
import { DocumentAction, DocumentHeader } from "./document-header";

/** Text that is not saved yet, by file: a look at another tab doesn't lose it. */
const drafts = new Map<string, string>();
registerClientStateResetListener(() => drafts.clear());

function HomePreview({ path, content }: { path: string; content: string }): React.JSX.Element {
  const platform = usePlatform();
  if (!content.trim()) return <p className="px-4 py-5 text-caption text-muted-foreground-3">This file is empty.</p>;
  if (/\.(md|markdown|mdx)$/i.test(path)) {
    return <article className="mx-auto max-w-3xl px-5 py-4 text-foreground [overflow-wrap:anywhere]"><Markdown mode="full" onUrlClick={(url) => void platform.openExternal(url)}>{content}</Markdown></article>;
  }
  if (/\.svg$/i.test(path)) {
    const clean = sanitizeSvg(content);
    if ("error" in clean) return <p className="px-4 py-5 text-caption text-muted-foreground-2">This picture can't be shown. {clean.error}</p>;
    return <div className="flex justify-center p-4 [&_svg]:h-auto [&_svg]:max-w-full" dangerouslySetInnerHTML={{ __html: clean.svg }} />;
  }
  if (/\.html?$/i.test(path)) return <iframe sandbox="" srcDoc={content} title={path} className="size-full bg-white" />;
  return <pre className="px-4 py-3 font-mono text-[12px] leading-[18px] break-words whitespace-pre-wrap text-foreground/90">{content}</pre>;
}

/** A file of the captain's home (SOUL.md, notes): read, and edited where the server allows it. */
export function HomeDocument({ botId, path, onFolder, onKeep }: { botId: string; path: string; onFolder: () => void; onKeep: () => void }): React.JSX.Element {
  const query = useBotFile(botId, path);
  const save = useSaveBotFile();
  const file = query.data;
  /** The text while it is edited; null shows the file. */
  const key = `${botId}:${path}`;
  const [draft, setText] = React.useState<string | null>(drafts.get(key) ?? null);
  const setDraft = (text: string | null) => {
    if (text === null || text === file?.content) drafts.delete(key);
    else drafts.set(key, text);
    setText(text);
    if (text !== null) onKeep();
  };
  const [copied, setCopied] = React.useState(false);
  const editing = draft !== null && Boolean(file?.editable);
  const dirty = editing && draft !== file?.content;
  const store = () => {
    if (!dirty || draft === null) return;
    save.mutate({ botId, path, content: draft }, { onSuccess: () => setDraft(null), onError: (err) => toast.error(err.message || `Couldn't save ${path}`) });
  };
  const copy = async () => {
    if (!(await copyText(draft ?? file?.content ?? ""))) return;
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };
  return (
    <div data-slot="home-document" className="flex min-h-0 flex-1 flex-col">
      <DocumentHeader root="Captain Home" path={path} onFolder={onFolder}>
        {dirty && <Button size="xs" disabled={save.isPending} onClick={store}>Save</Button>}
        {file?.editable && !editing && <DocumentAction label="Edit" icon={Pencil} onClick={() => setDraft(file.content)} />}
        {editing && <DocumentAction label={dirty ? "Discard changes" : "Preview"} icon={dirty ? Undo2 : Eye} onClick={() => setDraft(null)} />}
        <DocumentAction label="Copy content" icon={copied ? Check : Copy} disabled={!file} onClick={() => void copy()} />
      </DocumentHeader>
      <div className={cn("min-h-0 flex-1 overflow-auto", editing && "flex flex-col")}>
        {query.isLoading ? (
          <div aria-hidden="true" className="flex flex-col gap-2 p-4"><Skeleton className="h-5 w-1/3" /><Skeleton className="h-3.5 w-4/5" /><Skeleton className="h-3.5 w-2/3" /></div>
        ) : !file ? (
          <div className="flex items-center gap-1 px-4 py-4 text-caption text-muted-foreground-2">
            Couldn't read this file. {query.error?.message} <Button variant="ghost" size="xs" onClick={() => void query.refetch()}>Retry</Button>
          </div>
        ) : editing ? (
          <Textarea
            autoFocus
            aria-label={path}
            value={draft ?? ""}
            spellCheck={false}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (!(e.metaKey || e.ctrlKey) || (e.key !== "Enter" && e.key.toLowerCase() !== "s")) return;
              e.preventDefault();
              store();
            }}
            className="min-h-0 flex-1 resize-none rounded-none border-0 bg-transparent px-4 py-3 font-mono text-[12px] leading-[18px] shadow-none"
          />
        ) : (
          <HomePreview path={path} content={file.content} />
        )}
        {file?.truncated && !editing && <p className="px-4 pb-4 text-micro text-muted-foreground-3">Only the start of this large file is shown.</p>}
      </div>
    </div>
  );
}
