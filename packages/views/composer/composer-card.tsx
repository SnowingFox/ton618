import * as React from "react";
import { useParams } from "react-router-dom";
import {
  ArrowUp,
  CornerDownLeft,
  FileCode2,
  Folder,
  ImagePlus,
  ListTodo,
  MessageCircleQuestion,
  Minimize2,
  Paperclip,
  Plus,
  Square,
  Trash2,
  X,
  Zap,
} from "lucide-react";
import {
  useComposerStore,
  useModels,
  useTargetFiles,
  useThemeStore,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
  type PermissionMode,
  type TurnAttachment,
} from "@ton618/core";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { ModelPicker } from "../model-picker/model-picker";
import {
  findModelEntry,
  isModelCompatible,
  pickCompatibleModel,
} from "../model-picker/model-compat";
import {
  extractClipboardFiles,
  formatFileSize,
  processAttachmentFiles,
} from "./attachments";
import {
  BTW_PREFIX,
  PLAN_PREFIX,
  filterSlashCommands,
  getActiveMentionToken,
  getActiveSlashToken,
  resolveComposerSubmitAction,
  type SlashCommandItem,
} from "./composer-logic";
import { ContextUsageButton } from "./context-usage-popover";
import { HarnessMenu } from "./harness-menu";
import { PermissionMenu } from "./permission-menu";

export interface ComposerCardProps {
  value: string;
  onChange: (value: string) => void;
  onSubmit: (text: string) => void;
  onCancel?: () => void;
  /** While streaming, Enter / the send arrow call `onSteer ?? onSubmit`. */
  onSteer?: (text: string) => void;
  /** Ask a side question via `/btw <question>` without interrupting the main turn. */
  onBtw?: (question: string) => void;
  onCompact?: () => void;
  onClear?: () => void;
  /** Optional thread id for the context usage indicator & popover. */
  threadId?: string | null;
  /** Edge-to-edge + safe-area bottom padding on phones (<640px). */
  docked?: boolean;
  isStreaming?: boolean;
  isSubmitting?: boolean;
  placeholder?: string;
  target?: ExecutionTarget;
  cwd?: string;
  harness: HarnessId;
  onHarnessChange: (harness: HarnessId) => void;
  modelKey: string;
  routeId: string;
  onSelectModel: (entry: ModelCatalogEntry) => void;
  effort: EffortLevel;
  onEffortChange: (effort: EffortLevel) => void;
  fastMode: boolean;
  onFastModeChange: (fastMode: boolean) => void;
  planMode: boolean;
  onPlanModeChange: (planMode: boolean) => void;
  permissionMode?: PermissionMode;
  onPermissionModeChange?: (mode: PermissionMode) => void;
  attachments?: TurnAttachment[];
  onAddAttachment?: (attachment: TurnAttachment) => void;
  onRemoveAttachment?: (id: string) => void;
  autoFocus?: boolean;
  className?: string;
}

function clampEffort(efforts: readonly EffortLevel[], effort: EffortLevel): EffortLevel {
  if (efforts.length === 0 || efforts.includes(effort)) return effort;
  return efforts[Math.min(efforts.length - 1, 2)] ?? efforts[0] ?? effort;
}

export function ComposerCard({
  value,
  onChange,
  onSubmit,
  onCancel,
  onSteer,
  onBtw,
  onCompact,
  onClear,
  threadId,
  docked = false,
  isStreaming = false,
  isSubmitting = false,
  placeholder = "Ask anything, / for commands, @ for files…",
  target,
  cwd,
  harness,
  onHarnessChange,
  modelKey,
  routeId,
  onSelectModel,
  effort,
  onEffortChange,
  fastMode,
  onFastModeChange,
  planMode,
  onPlanModeChange,
  permissionMode = "bypassPermissions",
  onPermissionModeChange,
  attachments = [],
  onAddAttachment,
  onRemoveAttachment,
  autoFocus = false,
  className,
}: ComposerCardProps): React.JSX.Element {
  const { threadId: routeThreadId } = useParams<{ threadId?: string }>();
  const resolvedThreadId = threadId !== undefined ? threadId : routeThreadId;
  const enterToSend = useThemeStore((s) => s.enterToSend);
  const favorites = useComposerStore((s) => s.favorites);
  const modelsQuery = useModels();
  const models = modelsQuery.data;
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const chipRef = React.useRef<HTMLSpanElement>(null);
  const dragDepthRef = React.useRef(0);

  const [caretPos, setCaretPos] = React.useState(0);
  const [menuIndex, setMenuIndex] = React.useState(0);
  const [menuDismissed, setMenuDismissed] = React.useState(false);
  const [btwMode, setBtwMode] = React.useState(false);
  const [chipIndent, setChipIndent] = React.useState(0);
  const [isDraggingFiles, setIsDraggingFiles] = React.useState(false);
  const [lightboxAttachment, setLightboxAttachment] = React.useState<TurnAttachment | null>(null);

  const slashToken = React.useMemo(
    () => (menuDismissed ? null : getActiveSlashToken(value, caretPos)),
    [value, caretPos, menuDismissed],
  );

  const mentionToken = React.useMemo(
    () =>
      menuDismissed || slashToken
        ? null
        : getActiveMentionToken(value, caretPos),
    [value, caretPos, menuDismissed, slashToken],
  );

  const effectiveCwd = cwd || target?.defaultCwd;
  const filesQuery = useTargetFiles(
    target?.id,
    effectiveCwd,
    mentionToken?.query,
    { enabled: Boolean(mentionToken && target?.id && effectiveCwd) },
  );

  const filteredSlash = React.useMemo(
    () => (slashToken ? filterSlashCommands(slashToken.query) : []),
    [slashToken],
  );

  const mentionFiles = React.useMemo(() => {
    if (!mentionToken) return [];
    return (filesQuery.data ?? []).slice(0, 8);
  }, [mentionToken, filesQuery.data]);

  const slashOpen = Boolean(slashToken && filteredSlash.length > 0);
  const mentionOpen = Boolean(
    mentionToken && (mentionFiles.length > 0 || filesQuery.isLoading),
  );

  const imageAttachments = React.useMemo(
    () => attachments.filter((att) => att.kind === "image" && Boolean(att.dataUrl)),
    [attachments],
  );
  const nonImageAttachments = React.useMemo(
    () => attachments.filter((att) => !(att.kind === "image" && Boolean(att.dataUrl))),
    [attachments],
  );
  const hasUploadAttachments = React.useMemo(
    () => attachments.some((att) => att.kind === "image" || att.kind === "file"),
    [attachments],
  );

  // Active inline chip at the start of the input row: btw takes precedence while composing a side question.
  const activeChip: "btw" | "plan" | null = btwMode ? "btw" : planMode ? "plan" : null;

  // ---- Model selection that always respects harness compatibility ----------
  const applyModel = React.useCallback(
    (entry: ModelCatalogEntry) => {
      onSelectModel(entry);
      const nextEffort = clampEffort(entry.efforts ?? [], effort);
      if (nextEffort !== effort) onEffortChange(nextEffort);
      if (!entry.supportsFast && fastMode) onFastModeChange(false);
    },
    [onSelectModel, onEffortChange, onFastModeChange, effort, fastMode],
  );

  const handleHarnessSelect = (next: HarnessId) => {
    if (next === harness) return;
    onHarnessChange(next);
    if (!models || models.length === 0) return;
    const current = findModelEntry(models, modelKey, routeId);
    if (current && isModelCompatible(current, next)) return;
    const pick = pickCompatibleModel(models, next, { modelKey, routeId }, favorites);
    if (pick) applyModel(pick);
  };

  // Safety net: a persisted/loaded model that the harness can't run (e.g. a
  // DeepSeek route on Codex) is swapped for the best compatible one.
  const lastAutoFix = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!models || models.length === 0) return;
    const current = findModelEntry(models, modelKey, routeId);
    if (current && isModelCompatible(current, harness)) return;
    if (!current && modelKey) return; // unknown to the catalog: leave it alone
    const signature = `${harness}|${modelKey}|${routeId}`;
    if (lastAutoFix.current === signature) return;
    lastAutoFix.current = signature;
    const pick = pickCompatibleModel(models, harness, { modelKey, routeId }, favorites);
    if (pick && (pick.key !== modelKey || pick.routeId !== routeId)) applyModel(pick);
  }, [models, harness, modelKey, routeId, favorites, applyModel]);

  // ---- Layout -------------------------------------------------------------
  // Auto-grow textarea height smoothly; keep single line when empty so placeholder never wraps.
  React.useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    if (!value) {
      el.style.height = "";
      return;
    }
    el.style.height = "auto";
    const maxPx = 240;
    el.style.height = `${Math.min(el.scrollHeight, maxPx)}px`;
  }, [value, chipIndent]);

  // Inline chip sits at the start of the first line: indent line 1 by chip width.
  React.useLayoutEffect(() => {
    if (!activeChip) {
      setChipIndent(0);
      return;
    }
    const width = chipRef.current?.offsetWidth ?? 0;
    setChipIndent(width > 0 ? width + 6 : 0);
  }, [activeChip]);

  React.useEffect(() => {
    setMenuIndex(0);
  }, [slashToken?.query, mentionToken?.query]);

  React.useEffect(() => {
    if (autoFocus) {
      textareaRef.current?.focus();
    }
  }, [autoFocus]);

  const focusInputAt = (pos: number) => {
    window.requestAnimationFrame(() => {
      const el = textareaRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(pos, pos);
      setCaretPos(pos);
    });
  };

  // ---- File / Image Attachments -------------------------------------------
  const addIncomingFiles = React.useCallback(
    async (files: readonly File[]) => {
      if (!onAddAttachment || files.length === 0) return;
      const result = await processAttachmentFiles(files, attachments.length);
      for (const att of result.attachments) {
        onAddAttachment(att);
      }
      for (const msg of result.errors) {
        toast.error(msg);
      }
    },
    [attachments.length, onAddAttachment],
  );

  const handleFileInputChange = (event: React.ChangeEvent<HTMLInputElement>) => {
    const files = event.target.files ? Array.from(event.target.files) : [];
    event.target.value = "";
    if (files.length > 0) {
      void addIncomingFiles(files);
    }
    textareaRef.current?.focus();
  };

  const handlePaste = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    if (!onAddAttachment) return;
    const files = extractClipboardFiles(event.clipboardData);
    if (files.length === 0) return;
    const hasText = Boolean(event.clipboardData?.getData("text/plain"));
    if (!hasText) {
      event.preventDefault();
    }
    void addIncomingFiles(files);
  };

  const handleDragEnter = (event: React.DragEvent<HTMLDivElement>) => {
    if (!onAddAttachment || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    dragDepthRef.current += 1;
    setIsDraggingFiles(true);
  };

  const handleDragOver = (event: React.DragEvent<HTMLDivElement>) => {
    if (!onAddAttachment || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
  };

  const handleDragLeave = (event: React.DragEvent<HTMLDivElement>) => {
    if (!onAddAttachment || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setIsDraggingFiles(false);
    }
  };

  const handleDrop = (event: React.DragEvent<HTMLDivElement>) => {
    if (!onAddAttachment || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    dragDepthRef.current = 0;
    setIsDraggingFiles(false);
    const files = Array.from(event.dataTransfer.files);
    if (files.length > 0) {
      void addIncomingFiles(files);
    }
    textareaRef.current?.focus();
  };

  // ---- Commands & Input ---------------------------------------------------
  const executeSlash = (cmd: SlashCommandItem) => {
    onChange("");
    setMenuDismissed(false);
    switch (cmd.id) {
      case "plan":
        setBtwMode(false);
        onPlanModeChange(!planMode);
        break;
      case "btw":
        setBtwMode(true);
        break;
      case "fast":
        onFastModeChange(!fastMode);
        break;
      case "compact":
        onCompact?.();
        break;
      case "clear":
        setBtwMode(false);
        onClear?.();
        break;
    }
    textareaRef.current?.focus();
  };

  const insertFileMention = (filePath: string) => {
    if (!mentionToken) return;
    const before = value.slice(0, mentionToken.start);
    const after = value.slice(caretPos);
    const nextValue = `${before}@${filePath} ${after}`;
    onChange(nextValue);

    if (onAddAttachment) {
      const name = filePath.split("/").pop() ?? filePath;
      onAddAttachment({
        id: `mention:${filePath}`,
        kind: "mention",
        name,
        path: filePath,
      });
    }

    focusInputAt(before.length + filePath.length + 2);
  };

  const handleInputChange = (event: React.ChangeEvent<HTMLTextAreaElement>) => {
    let next = event.target.value;
    let caret = event.target.selectionStart ?? next.length;

    const btwPrefix = BTW_PREFIX.exec(next);
    if (btwPrefix) {
      next = next.slice(btwPrefix[0].length);
      caret = Math.max(0, caret - btwPrefix[0].length);
      if (!btwMode) setBtwMode(true);
      onChange(next);
      setMenuDismissed(false);
      focusInputAt(caret);
      return;
    }

    const planPrefix = PLAN_PREFIX.exec(next);
    if (planPrefix) {
      next = next.slice(planPrefix[0].length);
      caret = Math.max(0, caret - planPrefix[0].length);
      if (btwMode) setBtwMode(false);
      if (!planMode) onPlanModeChange(true);
      onChange(next);
      setMenuDismissed(false);
      focusInputAt(caret);
      return;
    }

    onChange(next);
    setCaretPos(caret);
    setMenuDismissed(false);
  };

  const trimmed = value.trim();
  const canSend = btwMode
    ? trimmed.length > 0
    : (trimmed.length > 0 || hasUploadAttachments) && !isSubmitting;

  const triggerPrimaryAction = () => {
    const action = resolveComposerSubmitAction({
      value,
      btwMode,
      isStreaming,
      hasAttachments: hasUploadAttachments,
    });

    switch (action.type) {
      case "none":
        return;
      case "slash":
        executeSlash(action.command);
        return;
      case "btw":
        onChange("");
        setBtwMode(false);
        if (onBtw) {
          onBtw(action.question);
        } else {
          toast.info("Open a thread to ask a /btw side question.");
        }
        return;
      case "steer":
        (onSteer ?? onSubmit)(action.text);
        return;
      case "submit":
        onSubmit(action.text);
        return;
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    // IME composition guard
    if (event.nativeEvent.isComposing || event.keyCode === 229) {
      return;
    }

    if (
      event.key === "Backspace" &&
      event.currentTarget.selectionStart === 0 &&
      event.currentTarget.selectionEnd === 0
    ) {
      if (btwMode) {
        event.preventDefault();
        setBtwMode(false);
        return;
      }
      if (planMode) {
        event.preventDefault();
        onPlanModeChange(false);
        return;
      }
    }

    if (slashOpen) {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        setMenuIndex((i) => (i + 1) % filteredSlash.length);
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        setMenuIndex(
          (i) => (i - 1 + filteredSlash.length) % filteredSlash.length,
        );
        return;
      }
      if (event.key === "Enter" || event.key === "Tab") {
        event.preventDefault();
        const item = filteredSlash[menuIndex];
        if (item) executeSlash(item);
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        setMenuDismissed(true);
        return;
      }
    }

    if (mentionOpen && mentionFiles.length > 0) {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        setMenuIndex((i) => (i + 1) % mentionFiles.length);
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        setMenuIndex(
          (i) => (i - 1 + mentionFiles.length) % mentionFiles.length,
        );
        return;
      }
      if (event.key === "Enter" || event.key === "Tab") {
        event.preventDefault();
        const file = mentionFiles[menuIndex];
        if (file) insertFileMention(file.path);
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        setMenuDismissed(true);
        return;
      }
    }

    const isModEnter =
      event.key === "Enter" && (event.metaKey || event.ctrlKey);
    const isPlainEnter =
      event.key === "Enter" &&
      !event.shiftKey &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey;

    if (isModEnter || (enterToSend && isPlainEnter)) {
      event.preventDefault();
      if (canSend) {
        triggerPrimaryAction();
      }
    }
  };

  const effectivePlaceholder = btwMode
    ? "Ask a side question without interrupting…"
    : isStreaming
      ? "Steer without interrupting"
      : planMode
        ? "Describe what to plan…"
        : placeholder;

  const showSendButton = !isStreaming || trimmed.length > 0 || hasUploadAttachments;

  return (
    <div
      data-slot="composer-card"
      data-plan-mode={planMode || undefined}
      data-btw-mode={btwMode || undefined}
      data-streaming={isStreaming || undefined}
      data-docked={docked || undefined}
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDrop}
      className={cn(
        "@container/composer relative flex flex-col rounded-[var(--radius-card)] bg-[var(--composer-surface,var(--card))] shadow-[var(--sh-composer)] transition-[box-shadow] duration-150 focus-within:shadow-[0_0_0_1px_var(--border-1),var(--sh-composer)]",
        docked &&
          "max-sm:rounded-none max-sm:pb-[var(--safe-bottom)] max-sm:shadow-none",
        className,
      )}
    >
      {/* Hidden file picker for "+" attach button */}
      {onAddAttachment && (
        <input
          ref={fileInputRef}
          type="file"
          multiple
          accept="image/png,image/jpeg,image/gif,image/webp,*/*"
          tabIndex={-1}
          aria-hidden="true"
          data-slot="composer-file-input"
          onChange={handleFileInputChange}
          className="hidden"
        />
      )}

      {/* Subtle Drag & Drop Overlay (absolute — zero layout shift) */}
      {isDraggingFiles && (
        <div
          data-slot="composer-drop-overlay"
          className={cn(
            "pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-2xl border border-dashed border-foreground/30 bg-card/90 backdrop-blur-[2px]",
            docked && "max-sm:rounded-none",
          )}
        >
          <div className="inline-flex items-center gap-2 rounded-full bg-secondary px-3.5 py-1.5 text-caption font-medium text-foreground shadow-plate">
            <ImagePlus className="size-4 text-muted-foreground-1" />
            <span>Drop images or files to attach</span>
          </div>
        </div>
      )}

      {/* Floating Slash Command Popup */}
      {slashOpen && (
        <div
          data-slot="composer-slash-menu"
          className="absolute right-0 bottom-full left-0 z-30 mb-2 overflow-hidden rounded-[var(--radius-overlay)] border-[0.5px] border-[var(--card-hairline)] bg-popover p-1 shadow-[var(--sh-overlay)]"
        >
          <div className="px-2 py-1 text-micro font-medium text-muted-foreground-2">
            Commands
          </div>
          {filteredSlash.map((item, idx) => (
            <button
              key={item.id}
              type="button"
              onMouseEnter={() => setMenuIndex(idx)}
              onMouseDown={(e) => {
                e.preventDefault();
                executeSlash(item);
              }}
              className={cn(
                "flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-caption transition-colors",
                idx === menuIndex
                  ? "bg-popover-hover text-foreground"
                  : "text-foreground/85",
              )}
            >
              <span className="flex size-5 shrink-0 items-center justify-center rounded-sm bg-secondary text-muted-foreground-1">
                {item.id === "plan" && <ListTodo className="size-3" />}
                {item.id === "btw" && <MessageCircleQuestion className="size-3" />}
                {item.id === "compact" && <Minimize2 className="size-3" />}
                {item.id === "fast" && <Zap className="size-3" />}
                {item.id === "clear" && <Trash2 className="size-3" />}
              </span>
              <span className="font-mono font-medium text-foreground">
                {item.command}
              </span>
              <span className="truncate text-muted-foreground-2">
                {item.description}
              </span>
            </button>
          ))}
        </div>
      )}

      {/* Floating @ File Mention Popup */}
      {mentionOpen && (
        <div
          data-slot="composer-mention-menu"
          className="absolute right-0 bottom-full left-0 z-30 mb-2 overflow-hidden rounded-[var(--radius-overlay)] border-[0.5px] border-[var(--card-hairline)] bg-popover p-1 shadow-[var(--sh-overlay)]"
        >
          <div className="flex items-center justify-between px-2 py-1 text-micro font-medium text-muted-foreground-2">
            <span>Mention file</span>
            {effectiveCwd && (
              <span className="truncate font-mono text-[10px] opacity-75">
                {effectiveCwd}
              </span>
            )}
          </div>
          {filesQuery.isLoading ? (
            <div className="px-2 py-3 text-caption text-muted-foreground-2">
              Searching files…
            </div>
          ) : (
            mentionFiles.map((file, idx) => (
              <button
                key={file.path}
                type="button"
                onMouseEnter={() => setMenuIndex(idx)}
                onMouseDown={(e) => {
                  e.preventDefault();
                  insertFileMention(file.path);
                }}
                className={cn(
                  "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-caption transition-colors",
                  idx === menuIndex
                    ? "bg-popover-hover text-foreground"
                    : "text-foreground/85",
                )}
              >
                {file.isDir ? (
                  <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
                ) : (
                  <FileCode2 className="size-3.5 shrink-0 text-muted-foreground-2" />
                )}
                <span className="truncate font-mono">{file.path}</span>
              </button>
            ))
          )}
        </div>
      )}

      {/* Attachments: 48px rounded image thumbnails + file/mention chips */}
      {attachments.length > 0 && (
        <div
          data-slot="composer-attachments"
          className="flex flex-col gap-2 px-3.5 pt-3"
        >
          {imageAttachments.length > 0 && (
            <div
              data-slot="composer-image-thumbnails"
              className="flex flex-wrap items-center gap-2"
            >
              {imageAttachments.map((att) => (
                <div
                  key={att.id}
                  data-slot="composer-image-thumb"
                  className="group/thumb relative size-12 shrink-0"
                >
                  <button
                    type="button"
                    onClick={() => setLightboxAttachment(att)}
                    aria-label={`Preview ${att.name}`}
                    className="block size-12 cursor-pointer overflow-hidden rounded-lg border border-border-2 bg-secondary outline-none transition-opacity hover:opacity-90 focus-visible:ring-1 focus-visible:ring-ring/40"
                  >
                    <img
                      src={att.dataUrl}
                      alt={att.name}
                      className="size-full object-cover"
                    />
                  </button>
                  {onRemoveAttachment && (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        onRemoveAttachment(att.id);
                      }}
                      aria-label={`Remove ${att.name}`}
                      className="absolute -top-1.5 -right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-full border border-card bg-foreground text-background shadow-plate transition-opacity hover:opacity-85 focus-visible:ring-1 focus-visible:ring-ring/40"
                    >
                      <X className="size-2.5" />
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}

          {nonImageAttachments.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {nonImageAttachments.map((att) => (
                <span
                  key={att.id}
                  className="inline-flex h-6 max-w-[220px] items-center gap-1.5 rounded-full border border-border-1 bg-secondary px-2 font-mono text-micro text-foreground"
                >
                  {att.kind === "mention" ? (
                    <FileCode2 className="size-3 shrink-0 text-muted-foreground-2" />
                  ) : (
                    <Paperclip className="size-3 shrink-0 text-muted-foreground-2" />
                  )}
                  <span className="truncate">{att.name}</span>
                  {att.size !== undefined && att.kind === "file" && (
                    <span className="shrink-0 text-[10px] text-muted-foreground-2">
                      {formatFileSize(att.size)}
                    </span>
                  )}
                  {onRemoveAttachment && (
                    <button
                      type="button"
                      onClick={() => onRemoveAttachment(att.id)}
                      aria-label={`Remove ${att.name}`}
                      className="ml-0.5 cursor-pointer rounded-full p-0.5 text-muted-foreground-2 hover:text-foreground"
                    >
                      <X className="size-2.5" />
                    </button>
                  )}
                </span>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Input row with inline Plan / btw chip at the start of line 1 */}
      <div className="relative">
        {activeChip === "plan" && (
          <div className="pointer-events-none absolute top-3 left-3.5 z-10 flex h-[22px] items-center">
            <span
              ref={chipRef}
              data-slot="composer-plan-chip"
              className="pointer-events-auto inline-flex h-5 items-center gap-1 rounded-full bg-orange-50 pr-1 pl-2 text-micro leading-none font-medium text-orange-700 ring-1 ring-inset ring-orange-600/15 [.dark_&]:bg-orange-500/15 [.dark_&]:text-orange-300 [.dark_&]:ring-orange-400/20"
            >
              <ListTodo className="size-3 shrink-0" />
              <span>Plan</span>
              <button
                type="button"
                aria-label="Exit plan mode"
                title="Exit plan mode"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  onPlanModeChange(false);
                  textareaRef.current?.focus();
                }}
                className="inline-flex size-3.5 cursor-pointer items-center justify-center rounded-full text-orange-700/80 transition-colors hover:bg-orange-200/70 hover:text-orange-900 [.dark_&]:text-orange-300/80 [.dark_&]:hover:bg-orange-400/20 [.dark_&]:hover:text-orange-100"
              >
                <X className="size-2.5" />
              </button>
            </span>
          </div>
        )}

        {activeChip === "btw" && (
          <div className="pointer-events-none absolute top-3 left-3.5 z-10 flex h-[22px] items-center">
            <span
              ref={chipRef}
              data-slot="composer-btw-chip"
              className="pointer-events-auto inline-flex h-5 items-center gap-1 rounded-full bg-secondary pr-1 pl-2 text-micro leading-none font-medium text-foreground ring-1 ring-inset ring-border-2"
            >
              <MessageCircleQuestion className="size-3 shrink-0 text-muted-foreground-1" />
              <span>btw</span>
              <button
                type="button"
                aria-label="Cancel side question"
                title="Cancel side question"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  setBtwMode(false);
                  textareaRef.current?.focus();
                }}
                className="inline-flex size-3.5 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 transition-colors hover:bg-secondary-hover hover:text-foreground"
              >
                <X className="size-2.5" />
              </button>
            </span>
          </div>
        )}

        <textarea
          ref={textareaRef}
          rows={1}
          value={value}
          onChange={handleInputChange}
          onPaste={handlePaste}
          onSelect={(e) => {
            setCaretPos(e.currentTarget.selectionStart ?? 0);
          }}
          onKeyDown={handleKeyDown}
          placeholder={effectivePlaceholder}
          style={chipIndent > 0 ? { textIndent: chipIndent } : undefined}
          className={cn(
            "block max-h-60 min-h-[48px] w-full resize-none bg-transparent px-3.5 pt-3 pb-2 text-body leading-[22px] text-foreground placeholder:truncate placeholder:text-muted-foreground-2 outline-none",
            !value && "overflow-hidden whitespace-nowrap text-ellipsis",
          )}
        />
      </div>

      {/* Bottom Toolbar: single row, progressive collapse by container width */}
      <div
        data-slot="composer-toolbar"
        className="flex flex-nowrap items-center justify-between gap-1.5 px-2.5 pb-2"
      >
        <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-0.5 sm:gap-1">
          {onAddAttachment && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    onClick={() => fileInputRef.current?.click()}
                    aria-label="Attach images or files"
                    data-slot="composer-attach-button"
                    className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors outline-none hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
                  />
                }
              >
                <Plus className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="top">Attach images or files</TooltipContent>
            </Tooltip>
          )}

          <HarnessMenu harness={harness} target={target} onSelect={handleHarnessSelect} />

          <span
            className="h-3.5 w-px shrink-0 bg-border-1 @max-[256px]/composer:hidden"
            aria-hidden="true"
          />

          <ModelPicker
            harness={harness}
            targetId={target?.id}
            modelKey={modelKey}
            routeId={routeId}
            effort={effort}
            fastMode={fastMode}
            onSelectModel={onSelectModel}
            onEffortChange={onEffortChange}
            onFastModeChange={onFastModeChange}
          />

          <Tooltip>
            <TooltipTrigger
              render={
                <button
                  type="button"
                  onClick={() => {
                    onPlanModeChange(!planMode);
                    textareaRef.current?.focus();
                  }}
                  aria-pressed={planMode}
                  aria-label="Plan mode"
                  data-slot="plan-mode-toggle"
                  className={cn(
                    "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40 @max-[256px]/composer:hidden",
                    planMode
                      ? "bg-orange-50 text-orange-700 hover:bg-orange-100/80 [.dark_&]:bg-orange-500/15 [.dark_&]:text-orange-300 [.dark_&]:hover:bg-orange-500/20"
                      : "text-muted-foreground-2 hover:bg-secondary hover:text-foreground",
                  )}
                />
              }
            >
              <ListTodo className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="top">
              {planMode ? "Plan mode on · Backspace removes chip" : "Plan mode · /plan"}
            </TooltipContent>
          </Tooltip>

          {onPermissionModeChange && (
            <PermissionMenu value={permissionMode} onChange={onPermissionModeChange} />
          )}
        </div>

        {/* Right Controls: Context usage ring + Stop while streaming + Send arrow (pinned right, never shrink) */}
        <div className="flex shrink-0 items-center gap-1.5">
          <ContextUsageButton threadId={resolvedThreadId} onCompact={onCompact} />

          {isStreaming && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    onClick={onCancel}
                    aria-label="Stop turn"
                    data-slot="composer-stop-button"
                    className="inline-flex size-7 cursor-pointer items-center justify-center rounded-full bg-secondary text-foreground outline-none transition-colors hover:bg-secondary-hover focus-visible:ring-1 focus-visible:ring-ring/40"
                  />
                }
              >
                <Square className="size-2.5 fill-current" />
              </TooltipTrigger>
              <TooltipContent side="top">Stop</TooltipContent>
            </Tooltip>
          )}
          {showSendButton && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    disabled={!canSend}
                    onClick={triggerPrimaryAction}
                    aria-label={
                      btwMode
                        ? "Ask side question"
                        : isStreaming
                          ? "Send without interrupting"
                          : "Send message"
                    }
                    data-slot="composer-send-button"
                    className={cn(
                      "inline-flex size-7 items-center justify-center rounded-full transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
                      canSend
                        ? "cursor-pointer bg-primary text-primary-foreground hover:bg-primary/90"
                        : "cursor-not-allowed bg-secondary text-muted-foreground-3",
                    )}
                  />
                }
              >
                <ArrowUp className="size-4" />
              </TooltipTrigger>
              <TooltipContent side="top">
                <span className="inline-flex items-center gap-1">
                  <span>
                    {btwMode
                      ? "Ask side question (/btw)"
                      : isStreaming
                        ? "Steer without interrupting"
                        : enterToSend
                          ? "Send"
                          : "Send (Cmd+Enter)"}
                  </span>
                  <CornerDownLeft className="size-3" />
                </span>
              </TooltipContent>
            </Tooltip>
          )}
        </div>
      </div>

      {/* Image Lightbox Dialog */}
      <Dialog
        open={lightboxAttachment !== null}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setLightboxAttachment(null);
        }}
      >
        <DialogContent
          data-slot="composer-image-lightbox"
          className="w-fit min-w-[min(320px,92vw)] max-w-[min(92vw,960px)] gap-2 p-2 sm:max-w-[min(92vw,960px)]"
        >
          <DialogTitle className="sr-only">
            {lightboxAttachment?.name ?? "Image preview"}
          </DialogTitle>
          {lightboxAttachment?.dataUrl && (
            <>
              <div className="flex max-h-[78dvh] items-center justify-center overflow-hidden rounded-lg bg-section">
                <img
                  src={lightboxAttachment.dataUrl}
                  alt={lightboxAttachment.name}
                  className="max-h-[78dvh] w-auto max-w-full object-contain"
                />
              </div>
              <div className="flex items-center justify-between gap-2 px-1.5 pb-0.5 text-caption text-muted-foreground-1">
                <span className="min-w-0 truncate font-medium text-foreground">
                  {lightboxAttachment.name}
                </span>
                <div className="flex shrink-0 items-center gap-2">
                  {lightboxAttachment.size !== undefined && (
                    <span className="font-mono text-micro tabular-nums text-muted-foreground-2">
                      {formatFileSize(lightboxAttachment.size)}
                    </span>
                  )}
                  {onRemoveAttachment && (
                    <button
                      type="button"
                      onClick={() => {
                        const id = lightboxAttachment.id;
                        setLightboxAttachment(null);
                        onRemoveAttachment(id);
                      }}
                      className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-destructive"
                    >
                      <Trash2 className="size-3" />
                      <span>Remove</span>
                    </button>
                  )}
                </div>
              </div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
