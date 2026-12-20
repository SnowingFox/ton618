import * as React from "react";
import {
  Check,
  Copy,
  FileCode2,
  FileText,
  Search,
} from "lucide-react";
import {
  usePlatform,
  useProjectFile,
  useProjectFiles,
  type Project,
} from "@ton618/core";
import {
  Button,
  CodeBlock,
  Input,
  Markdown,
  Pressable,
  Skeleton,
  cn,
  copyText,
} from "@ton618/ui";
import {
  DeviceOfflineNotice,
  isDeviceOfflineError,
} from "../common/device-offline-notice";
import { useDebouncedValue } from "./combobox";
import { detectCodeLanguage, formatFileSize } from "./project-ui";

export interface ProjectFilesTabProps {
  project: Project;
  initialPath?: string;
  /** Start a thread on a cloud machine instead (shown when the project's device is offline). */
  onUseCloud?: () => void;
}

export function ProjectFilesTab({
  project,
  initialPath,
  onUseCloud,
}: ProjectFilesTabProps): React.JSX.Element {
  const platform = usePlatform();
  const [filter, setFilter] = React.useState("");
  const debouncedFilter = useDebouncedValue(filter, 180);
  const [selectedPath, setSelectedPath] = React.useState<string | undefined>(
    initialPath,
  );
  const [showRawMarkdown, setShowRawMarkdown] = React.useState(false);
  const [copied, setCopied] = React.useState(false);

  const filesQuery = useProjectFiles(project.id, debouncedFilter || undefined);
  const files = React.useMemo(() => filesQuery.data ?? [], [filesQuery.data]);

  React.useEffect(() => {
    if (!selectedPath && files.length > 0) {
      const readme = files.find((f) => /^readme\.md$/i.test(f.path));
      setSelectedPath(readme?.path ?? files[0]!.path);
    }
  }, [files, selectedPath]);

  const fileQuery = useProjectFile(project.id, selectedPath);
  const fileData = fileQuery.data;
  const isMarkdown = Boolean(
    selectedPath && /\.(md|mdx|markdown)$/i.test(selectedPath),
  );
  const language = selectedPath ? detectCodeLanguage(selectedPath) : undefined;

  const handleCopyContent = async () => {
    if (!fileData?.content) return;
    if (await copyText(fileData.content)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-[1fr_260px]">
      {/* Left file preview */}
      <div className="flex min-w-0 flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        <div className="flex h-10 items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-4">
          <div className="flex min-w-0 items-center gap-2">
            <FileText className="size-3.5 shrink-0 text-muted-foreground-3" />
            <span className="truncate font-mono text-caption text-foreground">
              {selectedPath ?? "Select a file"}
            </span>
            {fileData && (
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                {formatFileSize(fileData.size)}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {isMarkdown && fileData && !fileData.binary && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => setShowRawMarkdown((v) => !v)}
              >
                {showRawMarkdown ? "Preview" : "Raw"}
              </Button>
            )}
            {fileData && !fileData.binary && fileData.content && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={handleCopyContent}
              >
                {copied ? (
                  <Check className="size-3 text-success" />
                ) : (
                  <Copy className="size-3" />
                )}
                <span>{copied ? "Copied" : "Copy"}</span>
              </Button>
            )}
          </div>
        </div>

        <div className="min-h-[360px] max-h-[600px] overflow-auto">
          {!selectedPath ? (
            <div className="flex h-full items-center justify-center p-8 text-caption text-muted-foreground-3">
              Choose a file on the right to inspect its contents.
            </div>
          ) : fileQuery.isLoading ? (
            <div className="flex flex-col gap-2 p-5">
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-4 w-full" />
              <Skeleton className="h-4 w-5/6" />
            </div>
          ) : fileQuery.error ? (
            project.targetId && isDeviceOfflineError(fileQuery.error) ? (
              <div className="p-6">
                <DeviceOfflineNotice
                  onUseCloud={project.repoUrl ? () => onUseCloud?.() : undefined}
                />
              </div>
            ) : (
              <div className="p-6 text-caption text-destructive">
                {fileQuery.error.message}
              </div>
            )
          ) : fileData?.binary ? (
            <div className="p-8 text-center text-caption text-muted-foreground-2">
              Binary file ({formatFileSize(fileData.size)}) — preview unavailable.
            </div>
          ) : fileData ? (
            <div className="flex flex-col">
              {fileData.truncated && (
                <div className="border-b-[0.5px] border-border-1 px-4 py-1.5 text-micro text-muted-foreground-2">
                  Showing first 256 KB of {formatFileSize(fileData.size)}.
                </div>
              )}
              {isMarkdown && !showRawMarkdown ? (
                <div className="px-6 py-5">
                  <Markdown
                    mode="full"
                    onUrlClick={(url) => void platform.openExternal(url)}
                  >
                    {fileData.content}
                  </Markdown>
                </div>
              ) : (
                <div className="p-3">
                  <CodeBlock
                    code={fileData.content}
                    language={language}
                    mode="full"
                    className="my-0"
                  />
                </div>
              )}
            </div>
          ) : null}
        </div>
      </div>

      {/* Right file list */}
      <div className="flex max-h-[600px] flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        <div className="border-b-[0.5px] border-border-1 p-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3 -translate-y-1/2 text-muted-foreground-3" />
            <Input
              type="text"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Filter files..."
              className="h-7 w-full rounded-md border-[0.5px] border-border-2 bg-field-bg py-0 pr-2 pl-7 text-micro text-foreground outline-none placeholder:text-muted-foreground-3 focus:border-ring focus-visible:border-ring focus-visible:shadow-none"
            />
          </div>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
          {filesQuery.isLoading ? (
            <div className="flex flex-col gap-1.5 p-2">
              <Skeleton className="h-5 w-full" />
              <Skeleton className="h-5 w-4/5" />
              <Skeleton className="h-5 w-3/4" />
            </div>
          ) : files.length === 0 ? (
            <p className="px-2 py-4 text-center text-micro text-muted-foreground-3">
              No files found
            </p>
          ) : (
            <div className="flex flex-col gap-0.5">
              {files.map((entry) => {
                const active = entry.path === selectedPath;
                return (
                  <Pressable
                    key={entry.path}
                    type="button"
                    onClick={() => {
                      setSelectedPath(entry.path);
                      setShowRawMarkdown(false);
                    }}
                    title={entry.path}
                    className={cn(
                      "flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left font-mono text-[11.5px] transition-colors",
                      active
                        ? "bg-row-active font-medium text-foreground"
                        : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
                    )}
                  >
                    <FileCode2 className="size-3 shrink-0 text-muted-foreground-3" />
                    <span className="truncate">{entry.path}</span>
                  </Pressable>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
