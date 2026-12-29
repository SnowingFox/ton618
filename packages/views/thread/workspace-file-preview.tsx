import * as React from "react";
import { File, Image as ImageIcon, RefreshCw } from "lucide-react";
import { usePlatform, type useTargetFile } from "@ton618/core";
import {
  Button,
  CodeViewer,
  EmptyState,
  Markdown,
  Skeleton,
  cn,
  getSvgTitle,
  sanitizeSvg,
  type LineHighlightRange,
} from "@ton618/ui";
import { formatFileSize } from "../projects/project-ui";
import {
  WorkspaceFilesStateView,
  type WorkspaceMachineInfo,
} from "./workspace-files-availability";
import type { WorkspaceFilesUnavailable } from "./workspace-files-state";
import type { extractFileLineChanges } from "./file-line-changes";

const SVG_CHECKER_STYLE: React.CSSProperties = {
  backgroundImage:
    "linear-gradient(45deg, var(--border-1) 25%, transparent 25%), linear-gradient(-45deg, var(--border-1) 25%, transparent 25%), linear-gradient(45deg, transparent 75%, var(--border-1) 75%), linear-gradient(-45deg, transparent 75%, var(--border-1) 75%)",
  backgroundSize: "16px 16px",
  backgroundPosition: "0 0, 0 8px, 8px -8px, -8px 0",
};

export interface FileViewerCanvasProps {
  filePath: string;
  fileData?: ReturnType<typeof useTargetFile>["data"];
  fileLoading: boolean;
  fileUnavailable: WorkspaceFilesUnavailable | null;
  fileMissing: boolean;
  machine: WorkspaceMachineInfo;
  isMarkdown: boolean;
  isSvg: boolean;
  isHtml: boolean;
  showSource: boolean;
  language?: string;
  wrap: boolean;
  lineChanges: ReturnType<typeof extractFileLineChanges>;
  highlightRange: LineHighlightRange | null;
  findQuery: string;
  scrollToLine: number | null;
  onLineClick: (lineNumber: number, shiftKey: boolean) => void;
  onShowSource: () => void;
  onRetry: () => void;
}

export function FileViewerCanvas({
  filePath,
  fileData,
  fileLoading,
  fileUnavailable,
  fileMissing,
  machine,
  isMarkdown,
  isSvg,
  isHtml,
  showSource,
  language,
  wrap,
  lineChanges,
  highlightRange,
  findQuery,
  scrollToLine,
  onLineClick,
  onShowSource,
  onRetry,
}: FileViewerCanvasProps): React.JSX.Element {
  const platform = usePlatform();
  const svgIdSeed = React.useId();

  const sanitizedSvg = React.useMemo(() => {
    if (!isSvg || showSource || !fileData || fileData.binary) return null;
    const prefix = `file-svg-${svgIdSeed.replace(/[^A-Za-z0-9_-]/g, "")}-`;
    return sanitizeSvg(fileData.content, prefix);
  }, [isSvg, showSource, fileData, svgIdSeed]);

  return (
    <div
      className={cn(
        "min-h-0 flex-1",
        isHtml && !showSource && fileData && !fileData.binary
          ? "flex flex-col overflow-hidden"
          : "overflow-auto",
      )}
    >
      {fileUnavailable ? (
        <div className="flex h-full min-h-[240px] flex-col">
          <WorkspaceFilesStateView
            state={fileUnavailable}
            machine={machine}
            onRetry={onRetry}
          />
        </div>
      ) : fileMissing ? (
        <div className="flex h-full min-h-[240px] flex-col">
          <EmptyState
            illustration="magnifier"
            title="File not found"
            description="It may have been moved or deleted, or not been written yet."
            detail={filePath}
            action={
              <Button type="button" variant="outline" size="xs" onClick={onRetry}>
                <RefreshCw className="size-3" />
                Retry
              </Button>
            }
          />
        </div>
      ) : fileLoading ? (
        <div className="flex flex-col gap-2 p-6">
          <Skeleton className="h-4 w-2/3" />
          <Skeleton className="h-4 w-5/6" />
          <Skeleton className="h-4 w-3/4" />
          <Skeleton className="h-4 w-4/5" />
        </div>
      ) : fileData?.binary ? (
        <div className="flex h-full flex-col items-center justify-center gap-1.5 px-6 text-center text-caption text-muted-foreground-2">
          <File className="size-6 opacity-40" />
          <span>
            Binary file ({formatFileSize(fileData.size)}) — text preview
            unavailable.
          </span>
        </div>
      ) : fileData ? (
        <div
          className={cn(
            "flex flex-col",
            isHtml && !showSource ? "min-h-0 flex-1" : "min-h-full",
          )}
        >
          {fileData.truncated && (
            <div className="border-b-[0.5px] border-border-1 px-4 py-1.5 text-micro text-muted-foreground-2">
              Showing first 256 KB of {formatFileSize(fileData.size)}.
            </div>
          )}
          {isMarkdown && !showSource ? (
            <div className="mx-auto w-full max-w-3xl px-6 py-5">
              <Markdown
                mode="full"
                onUrlClick={(url) => void platform.openExternal(url)}
              >
                {fileData.content}
              </Markdown>
            </div>
          ) : isSvg && !showSource ? (
            sanitizedSvg && "svg" in sanitizedSvg ? (
              <div
                data-slot="file-svg-preview"
                className="flex flex-1 items-center justify-center p-6"
              >
                <div
                  style={SVG_CHECKER_STYLE}
                  className="flex max-h-full max-w-full items-center justify-center overflow-auto rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-card p-6 shadow-plate"
                >
                  <div
                    role="img"
                    aria-label={getSvgTitle(sanitizedSvg.svg) ?? filePath}
                    className="flex items-center justify-center [&>svg]:h-auto [&>svg]:max-h-[70dvh] [&>svg]:max-w-full"
                    dangerouslySetInnerHTML={{ __html: sanitizedSvg.svg }}
                  />
                </div>
              </div>
            ) : (
              <div
                data-slot="file-svg-preview-error"
                className="mx-auto flex max-w-md flex-1 flex-col items-center justify-center gap-2 px-6 py-16 text-center"
              >
                <ImageIcon className="size-6 text-muted-foreground-3 opacity-60" />
                <p className="text-caption text-muted-foreground-1">
                  SVG preview unavailable
                  {sanitizedSvg && "error" in sanitizedSvg
                    ? ` (${sanitizedSvg.error})`
                    : ""}
                  .
                </p>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={onShowSource}
                >
                  View source
                </Button>
              </div>
            )
          ) : isHtml && !showSource ? (
            <div data-slot="file-html-preview" className="min-h-0 flex-1">
              <iframe
                sandbox=""
                title={filePath}
                srcDoc={fileData.content}
                className="h-full w-full bg-white"
              />
            </div>
          ) : (
            <CodeViewer
              code={fileData.content}
              language={language}
              wrap={wrap}
              lineChanges={lineChanges}
              highlightRange={highlightRange}
              searchQuery={findQuery}
              scrollToLine={scrollToLine}
              onLineClick={onLineClick}
            />
          )}
        </div>
      ) : null}
    </div>
  );
}
