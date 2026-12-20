import * as React from "react";
import { RotateCw, Save } from "lucide-react";
import { useBotFile, useBotMemory, useSaveBotFile } from "@ton618/core";
import {
  Button,
  Pressable,
  Skeleton,
  Textarea,
  cn,
  toast,
} from "@ton618/ui";
import { BotMemoryNotesList } from "../captains/bot-soul-panel";

type InstructionFile = "SOUL.md" | "CREW.md" | "NOTES.md" | "MEMORY.md";
const INSTRUCTION_FILES: readonly InstructionFile[] = [
  "SOUL.md",
  "CREW.md",
  "NOTES.md",
  "MEMORY.md",
];

/* -------------------------------------------------------------------------- */
/* Instructions & Memory Inline Tabbed Editor                                 */
/* -------------------------------------------------------------------------- */

export function InstructionsMemoryCard({ botId }: { botId: string }): React.JSX.Element {
  const [activeFile, setActiveFile] = React.useState<InstructionFile>("SOUL.md");
  const fileQuery = useBotFile(botId, activeFile);
  const memoryQuery = useBotMemory(botId, { enabled: activeFile === "MEMORY.md" });
  const saveFile = useSaveBotFile();

  const [draft, setDraft] = React.useState("");
  const [dirty, setDirty] = React.useState(false);

  React.useEffect(() => {
    setDirty(false);
  }, [activeFile, botId]);

  React.useEffect(() => {
    if (fileQuery.data && !dirty) {
      setDraft(fileQuery.data.content);
    }
  }, [fileQuery.data, dirty]);

  const handleSave = () => {
    saveFile.mutate(
      { botId, path: activeFile, content: draft },
      {
        onSuccess: () => {
          setDirty(false);
          toast.success(`${activeFile} saved`);
        },
        onError: (err) => toast.error(err.message || `Couldn't save ${activeFile}`),
      },
    );
  };

  const memory = memoryQuery.data;
  const overLineCap = memory ? memory.lineCount > memory.lineCap : false;

  return (
    <section
      data-slot="setup-instructions-card"
      className="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-micro font-medium text-muted-foreground-1">
          Instructions &amp; Memory
        </span>
        {activeFile === "MEMORY.md" && memory && (
          <span
            className={cn(
              "font-mono text-[10.5px] tabular-nums",
              overLineCap ? "text-foreground" : "text-muted-foreground-3",
            )}
          >
            {memory.lineCount} / {memory.lineCap} lines
          </span>
        )}
      </div>

      {/* Tab strip */}
      <div className="grid grid-cols-4 gap-0.5 rounded-md bg-secondary p-0.5">
        {INSTRUCTION_FILES.map((file) => (
          <Pressable
            key={file}
            type="button"
            aria-pressed={activeFile === file}
            onClick={() => setActiveFile(file)}
            className={cn(
              "h-6 cursor-pointer truncate rounded-[4px] px-1 font-mono text-[10.5px] font-medium transition-colors",
              activeFile === file
                ? "bg-popover text-foreground shadow-plate"
                : "text-muted-foreground-1 hover:text-foreground",
            )}
          >
            {file}
          </Pressable>
        ))}
      </div>

      {fileQuery.isLoading ? (
        <Skeleton className="h-[152px] w-full rounded-md" />
      ) : fileQuery.error && !fileQuery.data ? (
        <div className="flex flex-col gap-2 rounded-md border-[0.5px] border-dashed border-border-2 p-2.5">
          <p className="text-micro text-muted-foreground-2">
            {fileQuery.error.message || `Couldn't load ${activeFile}.`}
          </p>
          <Button
            type="button"
            variant="outline"
            size="xs"
            className="self-start"
            onClick={() => void fileQuery.refetch()}
          >
            <RotateCw className="size-3" />
            Retry
          </Button>
        </div>
      ) : (
        <div className="flex flex-col gap-1.5">
          <Textarea
            value={draft}
            spellCheck={false}
            onChange={(e) => {
              setDraft(e.target.value);
              setDirty(e.target.value !== (fileQuery.data?.content ?? ""));
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && dirty) {
                e.preventDefault();
                handleSave();
              }
            }}
            aria-label={activeFile}
            placeholder={
              activeFile === "CREW.md"
                ? "Shared engineering & PR rules injected into every crew thread…"
                : activeFile === "NOTES.md"
                  ? "Scratchpad and running notes for this bot…"
                  : `Edit ${activeFile}…`
            }
            className="min-h-[144px] max-h-[320px] resize-y font-mono text-micro leading-[17px]"
          />
          <div className="flex items-center justify-between gap-2">
            <span className="text-[10.5px] text-muted-foreground-3">
              {dirty ? "Unsaved changes · ⌘Enter to save" : "Synced with bot home"}
            </span>
            <div className="flex items-center gap-1.5">
              {dirty && (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    setDraft(fileQuery.data?.content ?? "");
                    setDirty(false);
                  }}
                >
                  Revert
                </Button>
              )}
              <Button
                variant="plate"
                type="button"
                size="xs"
                disabled={!dirty || saveFile.isPending}
                onClick={handleSave}
              >
                <Save className="size-3" />
                <span>{saveFile.isPending ? "Saving…" : "Save"}</span>
              </Button>
            </div>
          </div>
        </div>
      )}

      {activeFile === "MEMORY.md" && (
        <div className="flex flex-col gap-1.5 border-t-[0.5px] border-border-1 pt-2">
          <div className="flex items-center justify-between text-micro text-muted-foreground-2">
            <span className="font-mono font-medium text-foreground/85">memory/</span>
            {memory && (
              <span className="tabular-nums text-muted-foreground-3">
                {memory.notes.length} note{memory.notes.length === 1 ? "" : "s"}
              </span>
            )}
          </div>
          <BotMemoryNotesList
            notes={memory?.notes}
            loading={memoryQuery.isLoading || !memory}
          />
        </div>
      )}
    </section>
  );
}
