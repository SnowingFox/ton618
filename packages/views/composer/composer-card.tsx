import * as React from "react";
import { useParams } from "react-router-dom";
import {
  ArrowUp,
  Cloud,
  CornerDownLeft,
  Crown,
  FileCode2,
  GitPullRequest,
  ImagePlus,
  ListTodo,
  ListTree,
  MessageCircle,
  MessageCircleQuestion,
  Minimize2,
  Paperclip,
  Plus,
  Square,
  Trash2,
  UserRound,
  X,
  Zap,
} from "lucide-react";
import {
  useComposerStore,
  useModels,
  useTargetSkills,
  useThemeStore,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
  type PermissionMode,
  type SkillEntry,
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
  isModelSelectable,
  pickCompatibleModel,
} from "../model-picker/model-compat";
import {
  extractClipboardFiles,
  formatFileSize,
  processAttachmentFiles,
} from "./attachments";
import {
  filterSkills,
  filterSlashCommands,
  getActiveMentionToken,
  getActiveSlashToken,
  hasLeadingPlanToken,
  hasLeadingSideToken,
  prependLeadingPlanToken,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
  stripLeadingPlanToken,
  tokenizeComposerText,
  type ComposerSubmitMeta,
  type SlashCommandItem,
  type SlashMenuEntry,
} from "./composer-logic";
import { ContextUsageButton } from "./context-usage-popover";
import { HarnessMenu } from "./harness-menu";
import { MentionMenu } from "./mention-menu";
import {
  buildMentionRows,
  mentionInsertText,
  type MentionCategoryId,
  type MentionEntity,
  type MentionRow,
} from "./mention-model";
import { useMentionEntities } from "./use-mention-entities";

export interface ComposerCardProps {
  /** Controlled text. Omit it and pass `draftKey` to let the card own its draft. */
  value?: string;
  onChange?: (value: string) => void;
  /**
   * Read and write the draft for this thread straight from the composer store,
   * so typing re-renders only the card (not the page around it). `null` means
   * there is no thread yet: the input stays empty and edits are ignored.
   */
  draftKey?: string | null;
  onSubmit: (text: string, meta?: ComposerSubmitMeta) => void;
  onCancel?: () => void;
  /** While streaming, Enter / the send arrow call `onSteer ?? onSubmit`. */
  onSteer?: (text: string, meta?: ComposerSubmitMeta) => void;
  /** Open a side chat via `/side <question>` (or `/btw`) without interrupting the main turn. */
  onSide?: (question: string) => void;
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

// Toolbar children only depend on model/harness props, so typing (which
// re-renders the card) must not re-render them.
const MemoHarnessMenu = React.memo(HarnessMenu);
const MemoModelPicker = React.memo(ModelPicker);
const MemoContextUsageButton = React.memo(ContextUsageButton);

/** A callback whose identity never changes but always calls the latest `fn`. */
function useStableCallback<A extends unknown[], R>(fn: (...args: A) => R): (...args: A) => R {
  const ref = React.useRef(fn);
  React.useLayoutEffect(() => {
    ref.current = fn;
  });
  return React.useCallback((...args: A) => ref.current(...args), []);
}

function clampEffort(efforts: readonly EffortLevel[], effort: EffortLevel): EffortLevel {
  if (efforts.length === 0 || efforts.includes(effort)) return effort;
  return efforts[Math.min(efforts.length - 1, 2)] ?? efforts[0] ?? effort;
}

export function ComposerCard({
  value: valueProp,
  onChange: onChangeProp,
  draftKey,
  onSubmit,
  onCancel,
  onSteer,
  onSide,
  onCompact,
  onClear,
  threadId,
  docked = false,
  isStreaming = false,
  isSubmitting = false,
  placeholder = "Ask anything, / for commands & skills, @ for files…",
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
  const storeDraft = useComposerStore((s) =>
    draftKey ? (s.draftsByThread[draftKey] ?? "") : "",
  );
  const setStoreDraft = useComposerStore((s) => s.setDraft);
  const value = valueProp ?? storeDraft;
  const onChange = React.useCallback(
    (next: string) => {
      if (onChangeProp) onChangeProp(next);
      else if (draftKey) setStoreDraft(draftKey, next);
    },
    [onChangeProp, draftKey, setStoreDraft],
  );
  const modelsQuery = useModels();
  const models = modelsQuery.data;
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
  const backdropRef = React.useRef<HTMLDivElement>(null);
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const slashMenuRef = React.useRef<HTMLDivElement>(null);
  const dragDepthRef = React.useRef(0);

  const [caretPos, setCaretPos] = React.useState(0);
  const [menuIndex, setMenuIndex] = React.useState(0);
  const [menuDismissed, setMenuDismissed] = React.useState(false);
  const [scrollTop, setScrollTop] = React.useState(0);
  const [scrollbarGutter, setScrollbarGutter] = React.useState(0);
  const [hoveredTokenIndex, setHoveredTokenIndex] = React.useState<number | null>(null);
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
  const [mentionCategory, setMentionCategory] = React.useState<MentionCategoryId | null>(null);
  React.useEffect(() => {
    if (!mentionToken) setMentionCategory(null);
  }, [mentionToken]);
  const mentionData = useMentionEntities({
    open: Boolean(mentionToken),
    category: mentionCategory,
    query: mentionToken?.query ?? "",
    threadId: resolvedThreadId,
    targetId: target?.id,
    cwd: effectiveCwd,
    harness,
  });
  const skillsQuery = useTargetSkills(target?.id, effectiveCwd, harness, {
    enabled: Boolean(target?.id),
  });
  const availableSkills = skillsQuery.data ?? [];
  const knownSkillNames = React.useMemo(
    () => new Set(availableSkills.map((sk) => sk.name.toLowerCase())),
    [availableSkills],
  );

  const segments = React.useMemo(
    () => tokenizeComposerText(value, knownSkillNames),
    [value, knownSkillNames],
  );
  const hasHighlightedTokens = React.useMemo(
    () => segments.some((seg) => seg.kind !== "text"),
    [segments],
  );

  const hasPlanText = hasLeadingPlanToken(value);
  const planActive = planMode || hasPlanText;
  const hasSideText = hasLeadingSideToken(value);

  const filteredCommands = React.useMemo(
    () =>
      slashToken && slashToken.isAtStart
        ? filterSlashCommands(slashToken.query)
        : [],
    [slashToken],
  );
  const filteredSkills = React.useMemo(
    () =>
      slashToken && !hasSideText
        ? filterSkills(availableSkills, slashToken.query)
        : [],
    [slashToken, hasSideText, availableSkills],
  );
  const slashEntries = React.useMemo<SlashMenuEntry[]>(
    () => [
      ...filteredCommands.map((command) => ({
        kind: "command" as const,
        command,
      })),
      ...filteredSkills.map((skill) => ({ kind: "skill" as const, skill })),
    ],
    [filteredCommands, filteredSkills],
  );

  const mentionRows = React.useMemo<MentionRow[]>(
    () =>
      mentionToken
        ? buildMentionRows({
            query: mentionToken.query,
            category: mentionCategory,
            entities: mentionData.entities,
          })
        : [],
    [mentionToken, mentionCategory, mentionData.entities],
  );
  const mentionLoading = Boolean(
    mentionToken &&
      (mentionCategory
        ? mentionData.loading[mentionCategory]
        : mentionToken.query.trim() && Object.values(mentionData.loading).some(Boolean)),
  );

  const slashOpen = Boolean(slashToken && slashEntries.length > 0);
  const mentionOpen = Boolean(mentionToken);

  const imageAttachments = React.useMemo(
    () => attachments.filter((att) => att.kind === "image" && Boolean(att.dataUrl)),
    [attachments],
  );
  const nonImageAttachments = React.useMemo(
    () =>
      attachments.filter(
        (att) =>
          !(att.kind === "image" && Boolean(att.dataUrl)) &&
          att.kind !== "skill",
      ),
    [attachments],
  );
  const hasVisibleAttachments =
    imageAttachments.length > 0 || nonImageAttachments.length > 0;
  const hasUploadAttachments = React.useMemo(
    () => attachments.some((att) => att.kind === "image" || att.kind === "file"),
    [attachments],
  );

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

  const handleHarnessSelect = useStableCallback((next: HarnessId) => {
    if (next === harness) return;
    onHarnessChange(next);
    if (!models || models.length === 0) return;
    const current = findModelEntry(models, modelKey, routeId);
    if (current && isModelSelectable(current, next)) return;
    const pick = pickCompatibleModel(models, next, { modelKey, routeId }, favorites);
    if (pick) applyModel(pick);
  });
  const stableSelectModel = useStableCallback(onSelectModel);
  const stableEffortChange = useStableCallback(onEffortChange);
  const stableFastModeChange = useStableCallback(onFastModeChange);
  const stableCompact = useStableCallback(() => onCompact?.());

  // Safety net: a missing, removed, or harness-incompatible model (e.g. a
  // stale/deleted route or DeepSeek on Codex) is swapped for the best compatible one.
  const lastAutoFix = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!models || models.length === 0) return;
    const current = findModelEntry(models, modelKey, routeId);
    if (current && isModelSelectable(current, harness)) return;
    const signature = `${harness}|${modelKey}|${routeId}`;
    if (lastAutoFix.current === signature) return;
    lastAutoFix.current = signature;
    const pick = pickCompatibleModel(models, harness, { modelKey, routeId }, favorites);
    if (pick && (pick.key !== modelKey || pick.routeId !== routeId)) applyModel(pick);
  }, [models, harness, modelKey, routeId, favorites, applyModel]);

  const focusInputAt = React.useCallback((pos: number) => {
    window.requestAnimationFrame(() => {
      const el = textareaRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(pos, pos);
      setCaretPos(pos);
    });
  }, []);

  // Keep external Plan Mode triggers (e.g., HomePage pill, Command Palette) in
  // sync with literal `/plan ` text in the composer without touching drafts on
  // thread switches.
  const prevThreadRef = React.useRef(resolvedThreadId);
  const prevPlanModeRef = React.useRef(planMode);
  React.useEffect(() => {
    if (prevThreadRef.current !== resolvedThreadId) {
      prevThreadRef.current = resolvedThreadId;
      prevPlanModeRef.current = planMode;
      return;
    }
    const prevPlan = prevPlanModeRef.current;
    prevPlanModeRef.current = planMode;
    if (planMode === prevPlan) return;
    if (planMode && !hasLeadingPlanToken(value)) {
      const next = prependLeadingPlanToken(value);
      onChange(next);
      focusInputAt(next.length);
    } else if (!planMode && hasLeadingPlanToken(value)) {
      const next = stripLeadingPlanToken(value);
      onChange(next);
      if (document.activeElement === textareaRef.current) {
        focusInputAt(0);
      }
    }
  }, [planMode, resolvedThreadId, value, onChange, focusInputAt]);

  // ---- Layout -------------------------------------------------------------
  // Auto-grow textarea height smoothly; keep single line when empty so placeholder never wraps.
  React.useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    if (!value) {
      el.style.height = "";
      setScrollTop(0);
      setScrollbarGutter(0);
      return;
    }
    el.style.height = "auto";
    const maxPx = 240;
    el.style.height = `${Math.min(el.scrollHeight, maxPx)}px`;
    const gutter = Math.max(0, el.offsetWidth - el.clientWidth);
    setScrollbarGutter((prev) => (prev === gutter ? prev : gutter));
  }, [value]);

  React.useEffect(() => {
    if (!hasHighlightedTokens && hoveredTokenIndex !== null) {
      setHoveredTokenIndex(null);
    }
  }, [hasHighlightedTokens, hoveredTokenIndex]);

  React.useEffect(() => {
    setMenuIndex(0);
  }, [slashToken?.query, mentionToken?.query, mentionCategory]);

  React.useEffect(() => {
    if (!slashOpen) return;
    const active = slashMenuRef.current?.querySelector<HTMLElement>(
      `[data-slash-idx="${menuIndex}"]`,
    );
    active?.scrollIntoView({ block: "nearest" });
  }, [slashOpen, menuIndex]);

  React.useEffect(() => {
    if (autoFocus) {
      textareaRef.current?.focus();
    }
  }, [autoFocus]);

  // Hit-test backdrop token rects on mousemove so hovered pure-text tokens
  // underline natively even though the transparent textarea sits on top.
  const handleTextareaMouseMove = (
    event: React.MouseEvent<HTMLTextAreaElement>,
  ) => {
    if (!hasHighlightedTokens || !backdropRef.current) {
      if (hoveredTokenIndex !== null) setHoveredTokenIndex(null);
      return;
    }
    const { clientX, clientY } = event;
    const nodes = backdropRef.current.querySelectorAll<HTMLElement>(
      "[data-token-index]",
    );
    let hit: number | null = null;
    for (const node of nodes) {
      const rects = node.getClientRects();
      for (let i = 0; i < rects.length; i++) {
        const r = rects[i];
        if (
          r &&
          clientX >= r.left &&
          clientX <= r.right &&
          clientY >= r.top &&
          clientY <= r.bottom
        ) {
          const parsed = Number(node.dataset.tokenIndex);
          if (!Number.isNaN(parsed)) hit = parsed;
          break;
        }
      }
      if (hit !== null) break;
    }
    if (hit !== hoveredTokenIndex) {
      setHoveredTokenIndex(hit);
    }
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

  // ---- Commands, Skills & Input -------------------------------------------
  const syncPlanModeFromText = (nextText: string) => {
    const nextHasPlan = hasLeadingPlanToken(nextText);
    if (nextHasPlan !== planMode) {
      prevPlanModeRef.current = nextHasPlan;
      onPlanModeChange(nextHasPlan);
    }
  };

  const replaceActiveSlashWithText = (tokenText: string) => {
    const start = slashToken?.start ?? 0;
    const before = value.slice(0, start);
    const after = value.slice(caretPos);
    const needsSpace = after.length === 0 || !/^\s/.test(after);
    const inserted = needsSpace ? `${tokenText} ` : tokenText;
    const nextValue = `${before}${inserted}${after}`;
    onChange(nextValue);
    syncPlanModeFromText(nextValue);
    setMenuDismissed(false);
    focusInputAt(before.length + inserted.length);
  };

  const executeSlash = (cmd: SlashCommandItem) => {
    setMenuDismissed(false);
    switch (cmd.id) {
      case "plan":
        replaceActiveSlashWithText("/plan");
        return;
      case "side":
        replaceActiveSlashWithText("/side");
        return;
      case "fast":
        onChange("");
        onFastModeChange(!fastMode);
        textareaRef.current?.focus();
        return;
      case "compact":
        onChange("");
        onCompact?.();
        textareaRef.current?.focus();
        return;
      case "clear":
        onChange("");
        syncPlanModeFromText("");
        onClear?.();
        textareaRef.current?.focus();
        return;
    }
  };

  const selectSkill = (skill: SkillEntry) => {
    setMenuDismissed(false);
    replaceActiveSlashWithText(`/${skill.name}`);
  };

  /** Leave plan mode from the toolbar icon: drop the leading `/plan` and the mode. */
  const exitPlanMode = () => {
    const next = stripLeadingPlanToken(value);
    if (next !== value) onChange(next);
    prevPlanModeRef.current = false;
    if (planMode) onPlanModeChange(false);
    focusInputAt(0);
  };

  const executeSlashEntry = (entry: SlashMenuEntry) => {
    if (entry.kind === "command") {
      executeSlash(entry.command);
    } else {
      selectSkill(entry.skill);
    }
  };

  const insertMention = (entity: MentionEntity) => {
    if (!mentionToken) return;
    const before = value.slice(0, mentionToken.start);
    const after = value.slice(caretPos);
    const text = mentionInsertText(entity);
    onChange(`${before}${text}${after}`);
    if (onAddAttachment) onAddAttachment(entity.attachment);
    setMentionCategory(null);
    focusInputAt(before.length + text.length);
  };

  const selectMentionRow = (row: MentionRow) => {
    if (row.kind === "category") {
      setMentionCategory(row.category.id);
      setMenuIndex(0);
      // Drilling in starts a fresh search inside the category: drop the typed query.
      if (mentionToken && mentionToken.query) {
        const before = value.slice(0, mentionToken.start + 1);
        const after = value.slice(caretPos);
        onChange(`${before}${after}`);
        focusInputAt(before.length);
      } else {
        textareaRef.current?.focus();
      }
      return;
    }
    insertMention(row.entity);
  };

  const handleInputChange = (event: React.ChangeEvent<HTMLTextAreaElement>) => {
    const next = event.target.value;
    const caret = event.target.selectionStart ?? next.length;
    onChange(next);
    syncPlanModeFromText(next);
    setCaretPos(caret);
    setMenuDismissed(false);
  };

  const submitAction = React.useMemo(
    () =>
      resolveComposerSubmitAction({
        value,
        isStreaming,
        hasAttachments: hasUploadAttachments,
        availableSkills,
      }),
    [value, isStreaming, hasUploadAttachments, availableSkills],
  );

  const hasValidModel = React.useMemo(() => {
    // Allow sending while models are still loading if a modelKey is already configured;
    // once the catalog loads, require a compatible model in the catalog before starting a new turn.
    if (!models || models.length === 0) return Boolean(modelKey.trim());
    const current = findModelEntry(models, modelKey, routeId);
    return Boolean(current && isModelSelectable(current, harness));
  }, [models, modelKey, routeId, harness]);

  const requiresModel = submitAction.type === "submit";
  const canSend =
    submitAction.type === "side"
      ? true
      : submitAction.type !== "none" &&
        !isSubmitting &&
        (!requiresModel || hasValidModel);

  const triggerPrimaryAction = () => {
    switch (submitAction.type) {
      case "none":
        return;
      case "slash":
        executeSlash(submitAction.command);
        return;
      case "side":
        onChange("");
        if (onSide) {
          onSide(submitAction.question);
        } else {
          toast.info("Open a thread to start a /side chat.");
        }
        return;
      case "steer":
        (onSteer ?? onSubmit)(submitAction.text, {
          planMode: submitAction.planMode,
          skills: submitAction.skills,
        });
        return;
      case "submit":
        if (!hasValidModel) {
          toast.error("Select a model before sending.");
          return;
        }
        onSubmit(submitAction.text, {
          planMode: submitAction.planMode,
          skills: submitAction.skills,
        });
        return;
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    // IME composition guard
    if (event.nativeEvent.isComposing || event.keyCode === 229) {
      return;
    }

    if (slashOpen) {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        setMenuIndex((i) => (i + 1) % slashEntries.length);
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        setMenuIndex(
          (i) => (i - 1 + slashEntries.length) % slashEntries.length,
        );
        return;
      }
      if (event.key === "Enter" || event.key === "Tab") {
        event.preventDefault();
        const item = slashEntries[menuIndex];
        if (item) executeSlashEntry(item);
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        setMenuDismissed(true);
        return;
      }
    }

    if (mentionOpen) {
      const count = mentionRows.length;
      if (event.key === "ArrowDown" && count > 0) {
        event.preventDefault();
        setMenuIndex((i) => (i + 1) % count);
        return;
      }
      if (event.key === "ArrowUp" && count > 0) {
        event.preventDefault();
        setMenuIndex((i) => (i - 1 + count) % count);
        return;
      }
      if ((event.key === "Enter" || event.key === "Tab") && count > 0) {
        event.preventDefault();
        const row = mentionRows[Math.min(menuIndex, count - 1)];
        if (row) selectMentionRow(row);
        return;
      }
      if (event.key === "ArrowRight" && count > 0) {
        const row = mentionRows[Math.min(menuIndex, count - 1)];
        if (row?.kind === "category") {
          event.preventDefault();
          selectMentionRow(row);
          return;
        }
      }
      if (
        mentionCategory &&
        (event.key === "ArrowLeft" || event.key === "Backspace") &&
        !(mentionToken?.query ?? "")
      ) {
        event.preventDefault();
        setMentionCategory(null);
        setMenuIndex(0);
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        if (mentionCategory) {
          setMentionCategory(null);
          setMenuIndex(0);
        } else {
          setMenuDismissed(true);
        }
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

  const effectivePlaceholder = isStreaming
    ? "Steer without interrupting"
    : placeholder;

  const primaryControl = resolveComposerPrimaryControl({
    isStreaming,
    value,
    hasAttachments: hasUploadAttachments,
  });

  return (
    <div
      data-slot="composer-card"
      data-plan-mode={hasPlanText || undefined}
      data-side-mode={hasSideText || undefined}
      data-streaming={isStreaming || undefined}
      data-docked={docked || undefined}
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDrop}
      className={cn(
        "@container/composer relative flex flex-col rounded-[var(--radius-card)] border-[0.5px] border-border-2 bg-[var(--composer-surface,var(--card))] shadow-[var(--sh-composer)] transition-[box-shadow,border-color] duration-150 focus-within:border-border-3 focus-within:shadow-[0_0_0_1px_var(--border-1),var(--sh-composer)]",
        "max-sm:rounded-2xl max-sm:border max-sm:border-border-2 max-sm:shadow-[0_2px_10px_oklch(0%_0_0/0.06),0_1px_2px_oklch(0%_0_0/0.05)] max-sm:focus-within:border-border-3 max-sm:focus-within:shadow-[0_0_0_1px_var(--border-2),0_2px_10px_oklch(0%_0_0/0.07)]",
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
          className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-2xl border border-dashed border-foreground/30 bg-card/90 backdrop-blur-[2px]"
        >
          <div className="inline-flex items-center gap-2 rounded-full bg-secondary px-3.5 py-1.5 text-caption font-medium text-foreground shadow-plate">
            <ImagePlus className="size-4 text-muted-foreground-1" />
            <span>Drop images or files to attach</span>
          </div>
        </div>
      )}

      {/* Floating Slash Commands & Skills Popup */}
      {slashOpen && (
        <div
          ref={slashMenuRef}
          data-slot="composer-slash-menu"
          className="absolute right-0 bottom-full left-0 z-30 mb-2 max-h-72 overflow-y-auto rounded-[var(--radius-overlay)] border-[0.5px] border-[var(--card-hairline)] bg-popover p-1 shadow-[var(--sh-overlay)]"
        >
          {filteredCommands.length > 0 && (
            <>
              <div className="px-2 py-1 text-micro font-medium text-muted-foreground-2">
                Commands
              </div>
              {filteredCommands.map((item, idx) => (
                <button
                  key={item.id}
                  type="button"
                  data-slash-idx={idx}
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
                    {item.id === "side" && (
                      <MessageCircleQuestion className="size-3" />
                    )}
                    {item.id === "compact" && <Minimize2 className="size-3" />}
                    {item.id === "fast" && <Zap className="size-3" />}
                    {item.id === "clear" && <Trash2 className="size-3" />}
                  </span>
                  <span
                    className={cn(
                      "shrink-0 font-medium",
                      item.id === "plan"
                        ? "text-token-plan"
                        : item.id === "side"
                          ? "text-token-btw"
                          : "font-mono text-foreground",
                    )}
                  >
                    {item.command}
                  </span>
                  <span className="truncate text-muted-foreground-2">
                    {item.description}
                  </span>
                </button>
              ))}
            </>
          )}

          {filteredSkills.length > 0 && (
            <>
              <div
                className={cn(
                  "flex items-center justify-between px-2 py-1 text-micro font-medium text-muted-foreground-2",
                  filteredCommands.length > 0 &&
                    "mt-1 border-t-[0.5px] border-border-1 pt-1.5",
                )}
              >
                <span>Skills</span>
                <span className="tabular-nums opacity-70">
                  {filteredSkills.length}
                </span>
              </div>
              {filteredSkills.map((skill, skillIdx) => {
                const idx = filteredCommands.length + skillIdx;
                return (
                  <button
                    key={`${skill.scope}:${skill.name}`}
                    type="button"
                    data-slash-idx={idx}
                    onMouseEnter={() => setMenuIndex(idx)}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      selectSkill(skill);
                    }}
                    className={cn(
                      "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-caption transition-colors",
                      idx === menuIndex
                        ? "bg-popover-hover text-foreground"
                        : "text-foreground/85",
                    )}
                  >
                    <span className="shrink-0 font-medium text-token-skill">
                      /{skill.name}
                    </span>
                    {skill.description && (
                      <span className="min-w-0 flex-1 truncate text-muted-foreground-2">
                        {skill.description}
                      </span>
                    )}
                    {skill.scope !== "user" && (
                      <span className="ml-auto shrink-0 text-[10.5px] text-muted-foreground-3">
                        {skill.scope}
                      </span>
                    )}
                  </button>
                );
              })}
            </>
          )}
        </div>
      )}

      {/* Floating categorized @ mention menu */}
      {mentionOpen && (
        <MentionMenu
          rows={mentionRows}
          category={mentionCategory}
          highlighted={Math.min(menuIndex, Math.max(0, mentionRows.length - 1))}
          loading={mentionLoading}
          onHighlight={setMenuIndex}
          onSelectRow={selectMentionRow}
          onBack={() => {
            setMentionCategory(null);
            setMenuIndex(0);
            textareaRef.current?.focus();
          }}
        />
      )}

      {/* Attachments: 48px rounded image thumbnails + file/mention chips */}
      {hasVisibleAttachments && (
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
                  <AttachmentKindIcon kind={att.kind} />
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

      {/* Editable textarea with pixel-aligned inline color/underline syntax highlight */}
      <div className="relative overflow-hidden">
        {hasHighlightedTokens && (
          <div
            ref={backdropRef}
            aria-hidden="true"
            data-slot="composer-highlight-backdrop"
            style={{
              transform: scrollTop > 0 ? `translateY(${-scrollTop}px)` : undefined,
              paddingRight:
                scrollbarGutter > 0 ? `${14 + scrollbarGutter}px` : undefined,
            }}
            className="pointer-events-none absolute inset-x-0 top-0 z-0 px-3.5 pt-2.5 pb-1.5 text-[13.5px] font-normal leading-[21px] whitespace-pre-wrap break-words text-foreground max-sm:px-3 max-sm:pt-2 max-sm:pb-1"
          >
            {segments.map((seg, idx) =>
              seg.kind === "text" ? (
                <React.Fragment key={idx}>{seg.text}</React.Fragment>
              ) : (
                <span
                  key={idx}
                  data-token-index={idx}
                  data-token-kind={seg.kind}
                  className={cn(
                    seg.kind === "plan" && "text-token-plan",
                    seg.kind === "btw" && "text-token-btw",
                    seg.kind === "skill" && "text-token-skill",
                    hoveredTokenIndex === idx &&
                      "underline decoration-[1.5px] underline-offset-[3px]",
                  )}
                >
                  {seg.text}
                </span>
              ),
            )}
            {value.endsWith("\n") ? "​" : null}
          </div>
        )}

        <textarea
          ref={textareaRef}
          rows={1}
          value={value}
          onChange={handleInputChange}
          onPaste={handlePaste}
          onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
          onMouseMove={handleTextareaMouseMove}
          onMouseLeave={() => {
            if (hoveredTokenIndex !== null) setHoveredTokenIndex(null);
          }}
          onSelect={(e) => {
            setCaretPos(e.currentTarget.selectionStart ?? 0);
          }}
          onKeyDown={handleKeyDown}
          placeholder={effectivePlaceholder}
          className={cn(
            "relative z-10 block max-h-60 min-h-[44px] w-full resize-none bg-transparent px-3.5 pt-2.5 pb-1.5 text-[13.5px] font-normal leading-[21px] text-foreground placeholder:truncate placeholder:text-muted-foreground-2 outline-none max-sm:max-h-36 max-sm:min-h-[38px] max-sm:px-3 max-sm:pt-2 max-sm:pb-1",
            value ? "whitespace-pre-wrap break-words" : "overflow-hidden whitespace-nowrap text-ellipsis",
            hasHighlightedTokens &&
              "[-webkit-text-fill-color:transparent] caret-foreground [&::placeholder]:[-webkit-text-fill-color:var(--muted-foreground-2)]",
          )}
        />
      </div>

      {/* Bottom Toolbar: single row, progressive collapse by container width */}
      <div
        data-slot="composer-toolbar"
        className="flex flex-nowrap items-center justify-between gap-1.5 px-2 pb-1.5"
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

          {planActive && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={exitPlanMode}
                    aria-label="Exit plan mode"
                    data-slot="composer-plan-indicator"
                    className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-token-plan transition-colors outline-none hover:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40"
                  />
                }
              >
                <ListTodo className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="top">Plan mode · click to exit</TooltipContent>
            </Tooltip>
          )}

          <MemoHarnessMenu harness={harness} target={target} onSelect={handleHarnessSelect} />

          <span
            className="h-3.5 w-px shrink-0 bg-border-1 @max-[256px]/composer:hidden"
            aria-hidden="true"
          />

          <MemoModelPicker
            harness={harness}
            targetId={target?.id}
            modelKey={modelKey}
            routeId={routeId}
            effort={effort}
            fastMode={fastMode}
            onSelectModel={stableSelectModel}
            onEffortChange={stableEffortChange}
            onFastModeChange={stableFastModeChange}
          />
        </div>

        {/* Right Controls: Context usage ring + single primary action (Stop while streaming with empty input, Send otherwise) */}
        <div className="flex shrink-0 items-center gap-1.5">
          <MemoContextUsageButton
            threadId={resolvedThreadId}
            onCompact={onCompact ? stableCompact : undefined}
          />

          {primaryControl === "stop" ? (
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
          ) : (
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    disabled={!canSend}
                    onClick={triggerPrimaryAction}
                    aria-label={
                      hasSideText
                        ? "Open side chat"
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
                    {hasSideText
                      ? "Open side chat (/side)"
                      : requiresModel && !hasValidModel
                        ? "Select a model to send"
                        : isStreaming
                          ? "Steer without interrupting"
                          : enterToSend
                            ? "Send"
                            : "Send (Cmd+Enter)"}
                  </span>
                  {!(requiresModel && !hasValidModel) && (
                    <CornerDownLeft className="size-3" />
                  )}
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

/** Leading icon of a composer attachment chip, by attachment kind. */
function AttachmentKindIcon({ kind }: { kind: TurnAttachment["kind"] }): React.JSX.Element {
  const cls = "size-3 shrink-0 text-muted-foreground-2";
  switch (kind) {
    case "mention":
      return <FileCode2 className={cls} />;
    case "thread":
      return <MessageCircle className={cls} />;
    case "captain":
      return <Crown className={cls} />;
    case "issue":
      return <ListTree className={cls} />;
    case "pr":
      return <GitPullRequest className={cls} />;
    case "person":
      return <UserRound className={cls} />;
    case "device":
      return <Cloud className={cls} />;
    case "subagent":
      return <ListTree className={cls} />;
    default:
      return <Paperclip className={cls} />;
  }
}
