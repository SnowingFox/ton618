import * as React from "react";
import { useParams } from "react-router-dom";
import {
  ArrowUp,
  CornerDownLeft,
  ListTodo,
  Plus,
  Square,
} from "lucide-react";
import {
  EMPTY_CLIPBOARD_PASTES,
  useComposerStore,
  useModels,
  useTargetSkills,
  useThemeStore,
  type ClipboardPaste,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
  type PermissionMode,
  type SkillEntry,
  type TurnAttachment,
  type TurnIntent,
} from "@ton618/core";
import {
  AutoHeight,
  DotGridLoader,
  HarnessLogo,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META } from "../common/format";
import { ModelPicker } from "../model-picker/model-picker";
import {
  filterCompatibleModels,
  findModelEntry,
  isModelCompatible,
  isModelSelectable,
  pickCompatibleModel,
  unpickableReason,
} from "../model-picker/model-compat";
import type { ComposerAttachmentItem } from "./attachments";
import { useAttachmentIntake } from "./attachment-intake";
import {
  AttachmentDropOverlay,
  AttachmentFileInput,
  AttachmentLightbox,
  ComposerAttachmentStrip,
} from "./composer-attachments";
import {
  filterSkills,
  filterSlashCommands,
  getActiveMentionToken,
  getActiveSlashToken,
  hasLeadingPlanToken,
  hasLeadingSideToken,
  outcomeKickoffText,
  prependLeadingPlanToken,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
  shouldShowComposerRunningIndicator,
  stripLeadingPlanToken,
  mentionTokensFromAttachments,
  pruneMentionAttachments,
  splitMentionSegments,
  tokenizeComposerText,
  type ComposerSubmitMeta,
  type ComposerTextSegment,
  type SlashCommandItem,
  type SlashMenuEntry,
} from "./composer-logic";
import { ContextUsageButton } from "./context-usage-popover";
import { HarnessMenu } from "./harness-menu";
import { MentionMenu } from "./mention-menu";
import { EFFORT_OPTIONS, SlashMenu, type SlashRow } from "./slash-menu";
import { useNavigation } from "../navigation";
import {
  buildMentionRows,
  mentionAttachment,
  mentionCategoryPrefix,
  mentionInsertText,
  parseMentionQuery,
  type MentionCategoryId,
  type MentionEntity,
  type MentionRow,
} from "./mention-model";
import { MentionHoverCard } from "./mention-hover-card";
import { ComposerMentionChip } from "./mention-chip";
import { loadRecentMentions, rememberMention } from "./recent-mentions";
import { isMentionAttachmentKind, toDisplayText, toWireText } from "./mention-tokens";
import { useMentionEntities } from "./use-mention-entities";
import { ClipboardPasteStrip } from "./clipboard-paste-chip";
import {
  RAW_PASTE_SHORTCUT_WINDOW_MS,
  expandClipboardPasteIntoText,
  isRawPasteShortcut,
  serializeComposerTextWithPastes,
} from "./clipboard-pastes";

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
  /** Open a side chat via `/side <question>` (or `/btw`) without interrupting the main turn. Return `false` if ignored (e.g. creation already in flight) to preserve the draft. */
  onSide?: (question: string) => boolean | void;
  /** `/outcomes` alone: open this captain's Outcomes (the panel tab). */
  onOpenOutcomes?: () => void;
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
  /** Optional controlled large-paste chips (otherwise stored per `draftKey` or local state). */
  clipboardPastes?: ClipboardPaste[];
  onAddClipboardPaste?: (paste: ClipboardPaste) => void;
  onRemoveClipboardPaste?: (id: string) => void;
  autoFocus?: boolean;
  /**
   * A side thread's composer (TON-163): the harness is its parent's and can't change, the turn
   * is read-only, and there is no plan mode or `/side` inside it. Shows the harness logo with a
   * quiet "Read-only" hint instead of the harness menu.
   */
  sideThread?: boolean;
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
  onOpenOutcomes,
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
  clipboardPastes: clipboardPastesProp,
  onAddClipboardPaste,
  onRemoveClipboardPaste,
  autoFocus = false,
  sideThread = false,
  className,
}: ComposerCardProps): React.JSX.Element {
  const { threadId: routeThreadId } = useParams<{ threadId?: string }>();
  const resolvedThreadId = threadId !== undefined ? threadId : routeThreadId;
  const nav = useNavigation();
  const enterToSend = useThemeStore((s) => s.enterToSend);
  const favorites = useComposerStore((s) => s.favorites);
  const storeDraft = useComposerStore((s) =>
    draftKey ? (s.draftsByThread[draftKey] ?? "") : "",
  );
  const setStoreDraft = useComposerStore((s) => s.setDraft);
  const clearStoreDraft = useComposerStore((s) => s.clearDraft);
  const storeClipboardPastes = useComposerStore((s) =>
    draftKey ? (s.clipboardPastesByThread?.[draftKey] ?? EMPTY_CLIPBOARD_PASTES) : EMPTY_CLIPBOARD_PASTES,
  );
  const addStoreClipboardPaste = useComposerStore((s) => s.addClipboardPaste);
  const removeStoreClipboardPaste = useComposerStore((s) => s.removeClipboardPaste);
  const clearStoreClipboardPastes = useComposerStore((s) => s.clearClipboardPastes);
  const [localClipboardPastes, setLocalClipboardPastes] = React.useState<ClipboardPaste[]>([]);
  const isControlledPastes = clipboardPastesProp !== undefined;
  const isStorePastes = !isControlledPastes && draftKey !== undefined;
  const clipboardPastes = isControlledPastes
    ? clipboardPastesProp
    : isStorePastes
      ? storeClipboardPastes
      : localClipboardPastes;
  const hasClipboardPastes = clipboardPastes.length > 0;
  const canAcceptLargePaste = isControlledPastes
    ? Boolean(onAddClipboardPaste)
    : !isStorePastes || Boolean(draftKey);
  const canRemoveClipboardPastes = !isControlledPastes || Boolean(onRemoveClipboardPaste);
  const rawPasteUntilRef = React.useRef(0);
  const cancelQueuedSendRef = React.useRef<() => void>(() => undefined);
  const lastSelectionRef = React.useRef<{ start: number; end: number } | undefined>(undefined);

  // Local fallback pastes and saved caret must not leak across threads when switching.
  React.useEffect(() => {
    lastSelectionRef.current = undefined;
    if (!isControlledPastes && !isStorePastes) {
      setLocalClipboardPastes([]);
    }
  }, [resolvedThreadId, draftKey, isControlledPastes, isStorePastes]);
  const value = valueProp ?? storeDraft;
  /** The last text this card wrote: any other value came from outside (a rewind, a restore). */
  const ownValueRef = React.useRef<string | undefined>(undefined);
  const onChange = React.useCallback(
    (next: string) => {
      ownValueRef.current = next;
      if (onChangeProp) onChangeProp(next);
      else if (draftKey) setStoreDraft(draftKey, next);
    },
    [onChangeProp, draftKey, setStoreDraft],
  );
  const modelsQuery = useModels();
  const models = modelsQuery.data;
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
  const backdropRef = React.useRef<HTMLDivElement>(null);
  const slashMenuRef = React.useRef<HTMLDivElement>(null);

  const [caretPos, setCaretPos] = React.useState(0);
  const [menuIndex, setMenuIndex] = React.useState(0);
  const [menuDismissed, setMenuDismissed] = React.useState(false);
  const [scrollTop, setScrollTop] = React.useState(0);
  const [scrollbarGutter, setScrollbarGutter] = React.useState(0);
  const [hoveredTokenIndex, setHoveredTokenIndex] = React.useState<number | null>(null);
  const [mentionHover, setMentionHover] = React.useState<{ att: TurnAttachment; rect: DOMRect } | null>(null);
  const mentionHoverTimer = React.useRef<number | undefined>(undefined);
  const cardHovered = React.useRef(false);
  const [lightboxId, setLightboxId] = React.useState<string | null>(null);
  const openLightbox = React.useCallback(
    (item: ComposerAttachmentItem) => setLightboxId(item.id),
    [],
  );
  const closeLightbox = React.useCallback(() => setLightboxId(null), []);
  const deferredSendRef = React.useRef<() => void>(() => undefined);

  const handleAddClipboardPaste = React.useCallback(
    (paste: ClipboardPaste) => {
      cancelQueuedSendRef.current();
      if (isControlledPastes) {
        onAddClipboardPaste?.(paste);
      } else if (isStorePastes) {
        if (draftKey) addStoreClipboardPaste(paste, draftKey);
      } else {
        setLocalClipboardPastes((prev) => [...prev, paste]);
      }
    },
    [isControlledPastes, onAddClipboardPaste, isStorePastes, draftKey, addStoreClipboardPaste],
  );

  const handleRemoveClipboardPaste = React.useCallback(
    (id: string) => {
      cancelQueuedSendRef.current();
      if (isControlledPastes) {
        onRemoveClipboardPaste?.(id);
      } else if (isStorePastes) {
        if (draftKey) removeStoreClipboardPaste(id, draftKey);
      } else {
        setLocalClipboardPastes((prev) => prev.filter((p) => p.id !== id));
      }
    },
    [isControlledPastes, onRemoveClipboardPaste, isStorePastes, draftKey, removeStoreClipboardPaste],
  );

  const clearComposerClipboardPastes = useStableCallback(() => {
    if (isControlledPastes) {
      if (onRemoveClipboardPaste) {
        for (const p of clipboardPastes) onRemoveClipboardPaste(p.id);
      }
      return;
    }
    if (isStorePastes) {
      if (draftKey) clearStoreClipboardPastes(draftKey);
    } else {
      setLocalClipboardPastes([]);
    }
  });

  const shouldBypassLargeTextPaste = React.useCallback(() => {
    const until = rawPasteUntilRef.current;
    rawPasteUntilRef.current = 0;
    return until > 0 && Date.now() <= until;
  }, []);

  // ---- File / Image Attachments & Large Paste Intake ----------------------
  const intake = useAttachmentIntake({
    attachments,
    onAdd: onAddAttachment,
    onRemove: onRemoveAttachment,
    onLargeTextPaste: canAcceptLargePaste ? handleAddClipboardPaste : undefined,
    shouldBypassLargeTextPaste: canAcceptLargePaste ? shouldBypassLargeTextPaste : undefined,
    onDeferredSend: () => deferredSendRef.current(),
    focusInput: () => textareaRef.current?.focus(),
    scopeKey: resolvedThreadId ?? draftKey ?? "__default__",
  });
  cancelQueuedSendRef.current = () => {
    if (intake.isWaitingToSend) intake.cancelQueuedSend();
  };
  const lightboxItem = React.useMemo(
    () => (lightboxId ? (intake.items.find((item) => item.id === lightboxId) ?? null) : null),
    [lightboxId, intake.items],
  );
  const canRemoveAttachments = Boolean(onRemoveAttachment || onAddAttachment);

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
  // The category is part of the text (TON-186): `@captain:ton` lists captains matching `ton`,
  // and picking "Captains" in the menu writes `captain:` after the `@`.
  const mentionQuery = React.useMemo(
    () => (mentionToken ? parseMentionQuery(mentionToken.query) : null),
    [mentionToken],
  );
  const mentionCategory: MentionCategoryId | null = mentionQuery?.category ?? null;
  const mentionSearch = mentionQuery?.query ?? "";
  const [recentMentions, setRecentMentions] = React.useState<MentionEntity[]>(() => loadRecentMentions());
  React.useEffect(() => {
    setMentionHover(null);
  }, [value]);
  const mentionData = useMentionEntities({
    open: Boolean(mentionToken),
    category: mentionCategory,
    query: mentionSearch,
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

  // Mentions in the draft are chips: `@`, an icon slot and the name, no prefix (TON-186).
  const mentionTokens = React.useMemo(
    () => mentionTokensFromAttachments(attachments, "composer"),
    [attachments],
  );
  const segments = React.useMemo(
    () => splitMentionSegments(tokenizeComposerText(value, knownSkillNames), mentionTokens),
    [value, knownSkillNames, mentionTokens],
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
        ? filterSlashCommands(slashToken.query).filter(
            // A side thread is read-only (no plan mode); `/side` there opens a sibling.
            (cmd) => !sideThread || (cmd.id !== "plan" && cmd.id !== "new"),
          )
        : [],
    [slashToken, sideThread],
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
            query: mentionSearch,
            category: mentionCategory,
            entities: mentionData.entities,
            recent: mentionCategory ? undefined : recentMentions,
          })
        : [],
    [mentionToken, mentionSearch, mentionCategory, mentionData.entities, recentMentions],
  );
  const mentionLoading = Boolean(
    mentionToken &&
      (mentionCategory
        ? mentionData.loading[mentionCategory]
        : mentionSearch.trim() && Object.values(mentionData.loading).some(Boolean)),
  );

  const [slashSubmenu, setSlashSubmenu] = React.useState<"model" | "reasoning" | null>(null);
  React.useEffect(() => {
    if (!slashToken) setSlashSubmenu(null);
  }, [slashToken]);
  const slashRows = React.useMemo<SlashRow[]>(() => {
    if (slashSubmenu === "model") {
      const q = (slashToken?.query ?? "").replace(/^model\s*/, "").trim().toLowerCase();
      // One row per model name: the current route wins, then a featured one, then the first.
      const byName = new Map<string, ModelCatalogEntry>();
      for (const m of filterCompatibleModels(models ?? [], harness)) {
        if (m.older) continue;
        if (q && !m.name.toLowerCase().includes(q) && !m.key.toLowerCase().includes(q)) continue;
        const key = m.name.trim().toLowerCase();
        const prev = byName.get(key);
        const isCurrent = m.key === modelKey && m.routeId === routeId;
        if (!prev || isCurrent || (!(prev.key === modelKey && prev.routeId === routeId) && m.featured && !prev.featured)) {
          byName.set(key, m);
        }
      }
      return [...byName.values()]
        .slice(0, 40)
        .map((m) => ({ kind: "model" as const, model: m, active: m.key === modelKey && m.routeId === routeId }));
    }
    if (slashSubmenu === "reasoning") {
      const current = findModelEntry(models ?? [], modelKey, routeId);
      const allowed = current?.efforts && current.efforts.length > 0 ? new Set(current.efforts) : null;
      return EFFORT_OPTIONS.filter((o) => !allowed || allowed.has(o.id)).map((o) => ({
        kind: "effort" as const,
        effort: o.id,
        label: o.label,
        active: o.id === effort,
      }));
    }
    return slashEntries.map((e): SlashRow => (e.kind === "command" ? { kind: "command", command: e.command } : { kind: "skill", skill: e.skill }));
  }, [slashSubmenu, slashToken?.query, models, harness, modelKey, routeId, effort, slashEntries]);

  const slashOpen = Boolean(slashToken && (slashRows.length > 0 || slashSubmenu));
  const mentionOpen = Boolean(mentionToken);

  const hasUploadAttachments = React.useMemo(
    () =>
      attachments.some((att) => att.kind === "image" || att.kind === "file") ||
      intake.hasProcessing,
    [attachments, intake.hasProcessing],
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
    if (current && isModelCompatible(current, next)) return;
    const pick = pickCompatibleModel(
      models.filter((m) => !unpickableReason(m)),
      next,
      { modelKey, routeId },
      favorites,
    );
    if (pick) applyModel(pick);
  });
  const stableSelectModel = useStableCallback(onSelectModel);
  const stableEffortChange = useStableCallback(onEffortChange);
  const stableFastModeChange = useStableCallback(onFastModeChange);
  const stableCompact = useStableCallback(() => onCompact?.());

  // Safety net for a new thread only: a missing, removed, harness-incompatible or not-yet-usable
  // model (a stale route, DeepSeek on Codex, a CLI subscription found but not connected or signed
  // out) is swapped for the best compatible one. An existing thread keeps its model whatever the
  // catalog says right now (TON-144): the catalog shifts when a device goes on or offline, and
  // rewriting the thread then silently moved it between routes. Its next turn says what to fix.
  const lastAutoFix = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (resolvedThreadId) return;
    if (!models || models.length === 0) return;
    const current = findModelEntry(models, modelKey, routeId);
    if (current && isModelSelectable(current, harness)) return;
    const signature = `${harness}|${modelKey}|${routeId}`;
    if (lastAutoFix.current === signature) return;
    lastAutoFix.current = signature;
    const pool = models.filter((m) => !unpickableReason(m));
    const pick = pickCompatibleModel(pool, harness, { modelKey, routeId }, favorites);
    if (pick && (pick.key !== modelKey || pick.routeId !== routeId)) applyModel(pick);
  }, [models, harness, modelKey, routeId, favorites, applyModel, resolvedThreadId]);

  const focusInputAt = React.useCallback((pos: number) => {
    lastSelectionRef.current = { start: pos, end: pos };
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
  }, [slashToken?.query, mentionSearch, mentionCategory, slashSubmenu]);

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
    // Hovering a blue @mention opens its card (after a short intent delay).
    const seg = hit !== null ? segments[hit] : undefined;
    window.clearTimeout(mentionHoverTimer.current);
    if (seg && seg.kind === "mention") {
      const att = attachments.find((a) => a.id === seg.attachmentId);
      const node = backdropRef.current.querySelector<HTMLElement>(`[data-token-index="${hit}"]`);
      if (att && node) {
        const rect = node.getBoundingClientRect();
        mentionHoverTimer.current = window.setTimeout(() => setMentionHover({ att, rect }), 220);
        return;
      }
    }
    mentionHoverTimer.current = window.setTimeout(() => {
      if (!cardHovered.current) setMentionHover(null);
    }, 160);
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

  const handleExpandClipboardPaste = useStableCallback((paste: ClipboardPaste) => {
    if (!canRemoveClipboardPastes) return;
    const { nextValue, nextCaret } = expandClipboardPasteIntoText(
      value,
      paste.text,
      lastSelectionRef.current,
    );
    if (intake.isWaitingToSend) intake.cancelQueuedSend();
    if (mentionTokens.size > 0) pruneMentions(nextValue);
    handleRemoveClipboardPaste(paste.id);
    setMenuDismissed(true);
    onChange(nextValue);
    syncPlanModeFromText(nextValue);
    focusInputAt(nextCaret);
  });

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
        intake.clear();
        clearComposerClipboardPastes();
        onChange("");
        syncPlanModeFromText("");
        onClear?.();
        textareaRef.current?.focus();
        return;
      case "outcomes":
        // Leaves `/outcomes ` in the composer: Enter opens the list, a goal after it asks the captain.
        replaceActiveSlashWithText("/outcomes");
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

  /** Clears the active `/…` token and returns focus to the composer. */
  const clearSlashToken = () => {
    const start = slashToken?.start ?? 0;
    const before = value.slice(0, start);
    const after = value.slice(caretPos);
    onChange(`${before}${after.replace(/^\s/, "")}`);
    setSlashSubmenu(null);
    focusInputAt(before.length);
  };

  const selectSlashRow = (row: SlashRow) => {
    switch (row.kind) {
      case "command":
        if (row.command.id === "model" || row.command.id === "reasoning") {
          setSlashSubmenu(row.command.id);
          setMenuIndex(0);
          return;
        }
        if (row.command.id === "new") {
          clearSlashToken();
          nav.push("/new");
          return;
        }
        executeSlash(row.command);
        return;
      case "skill":
        selectSkill(row.skill);
        return;
      case "model":
        applyModel(row.model);
        clearSlashToken();
        return;
      case "effort":
        onEffortChange(row.effort);
        clearSlashToken();
        return;
    }
  };

  const insertMention = (entity: MentionEntity) => {
    if (!mentionToken) return;
    const before = value.slice(0, mentionToken.start);
    const after = value.slice(caretPos);
    const text = mentionInsertText(entity);
    onChange(`${before}${text}${after.replace(/^ /, "")}`);
    if (onAddAttachment) onAddAttachment(mentionAttachment(entity));
    rememberMention(entity);
    setRecentMentions(loadRecentMentions());
    focusInputAt(before.length + text.length);
  };

  /**
   * Opens a category by writing its prefix after the `@` (`@captain:`), or goes back to the
   * category list by removing it. Drilling in starts a fresh search inside the category.
   */
  const setMentionCategory = (category: MentionCategoryId | null) => {
    if (!mentionToken) return;
    const before = value.slice(0, mentionToken.start + 1);
    const after = value.slice(caretPos);
    const typed = category ? mentionCategoryPrefix(category) : "";
    onChange(`${before}${typed}${after}`);
    setMenuIndex(0);
    focusInputAt(before.length + typed.length);
  };

  const selectMentionRow = (row: MentionRow) => {
    if (row.kind === "category") {
      setMentionCategory(row.category.id);
      return;
    }
    insertMention(row.entity);
  };

  /** A mention chip the caret touches from the given side (Backspace: it ends at the caret). */
  const chipAt = (pos: number, side: "before" | "after") =>
    segments.find(
      (seg): seg is Extract<ComposerTextSegment, { kind: "mention" }> =>
        seg.kind === "mention" && Boolean(seg.attachmentId) && (side === "before" ? seg.end === pos : seg.start === pos),
    );

  /** Backspace/Delete next to a chip removes the whole chip (it is one token, not letters). */
  const deleteChip = (event: React.KeyboardEvent<HTMLTextAreaElement>): boolean => {
    if (event.key !== "Backspace" && event.key !== "Delete") return false;
    if (event.metaKey || event.ctrlKey || event.altKey) return false;
    const el = event.currentTarget;
    if (el.selectionStart !== el.selectionEnd) return false;
    const seg = chipAt(el.selectionStart, event.key === "Backspace" ? "before" : "after");
    if (!seg) return false;
    event.preventDefault();
    const next = `${value.slice(0, seg.start)}${value.slice(seg.end)}`;
    pruneMentions(next, seg.attachmentId);
    onChange(next);
    focusInputAt(seg.start);
    return true;
  };

  /** The arrow key that moved the caret last, so it steps over a chip the way it was going. */
  const caretKeyRef = React.useRef<string | null>(null);

  /**
   * A collapsed caret never rests inside a chip: Left/Right step over it, anything else (a
   * click) lands on the nearer edge.
   */
  const snapCaretOutOfChip = (el: HTMLTextAreaElement): number => {
    const key = caretKeyRef.current;
    caretKeyRef.current = null;
    const pos = el.selectionStart ?? 0;
    if (pos !== el.selectionEnd) return pos;
    const seg = segments.find((s) => s.kind === "mention" && s.attachmentId && pos > s.start && pos < s.end);
    if (!seg) return pos;
    const target =
      key === "ArrowLeft" ? seg.start : key === "ArrowRight" ? seg.end : pos - seg.start < seg.end - pos ? seg.start : seg.end;
    el.setSelectionRange(target, target);
    return target;
  };

  // A draft put back in the composer from outside (a rewind, a failed send) holds the sent
  // `@captain:ton618` tokens: show them as chips again. Never while typing: a half-typed `@op`
  // must stay text.
  React.useEffect(() => {
    if (value === ownValueRef.current) return;
    ownValueRef.current = value;
    lastSelectionRef.current = undefined;
    if (!value.includes("@") || mentionTokens.size === 0) return;
    const display = toDisplayText(value, attachments);
    if (display !== value) onChange(display);
  }, [value, attachments, mentionTokens, onChange]);

  const pruneMentions = useStableCallback((text: string, removedId?: string) => {
    if (!onRemoveAttachment) return;
    const kept = new Set(pruneMentionAttachments(text, attachments, removedId).map((a) => a.id));
    for (const att of attachments) {
      if (!kept.has(att.id)) onRemoveAttachment(att.id);
    }
  });

  const handleInputChange = (event: React.ChangeEvent<HTMLTextAreaElement>) => {
    const next = event.target.value;
    if (intake.isWaitingToSend) intake.cancelQueuedSend();
    if (mentionTokens.size > 0) pruneMentions(next);
    window.clearTimeout(mentionHoverTimer.current);
    setMentionHover(null);
    const caret = event.target.selectionStart ?? next.length;
    lastSelectionRef.current = { start: caret, end: event.target.selectionEnd ?? caret };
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
        hasClipboardPastes,
        availableSkills,
      }),
    [value, isStreaming, hasUploadAttachments, hasClipboardPastes, availableSkills],
  );

  const hasValidModel = React.useMemo(() => {
    // Allow sending while models are still loading if a modelKey is already configured;
    // once the catalog loads, require a compatible model in the catalog before starting a new turn.
    if (!models || models.length === 0) return Boolean(modelKey.trim());
    const current = findModelEntry(models, modelKey, routeId);
    // A thread on a route that needs a click still sends: its turn explains the fix.
    return Boolean(current && isModelCompatible(current, harness));
  }, [models, modelKey, routeId, harness]);

  const requiresModel = submitAction.type === "submit";
  const canSend =
    submitAction.type === "side" || submitAction.type === "outcomes"
      ? true
      : submitAction.type !== "none" &&
        !isSubmitting &&
        (!requiresModel || hasValidModel);

  const serializeSubmitText = (rawText: string, intent?: TurnIntent): string => {
    const wireTyped = toWireText(rawText, attachments);
    if (intent === "outcome_new" && !wireTyped && clipboardPastes.length > 0) {
      return outcomeKickoffText(serializeComposerTextWithPastes("", clipboardPastes));
    }
    return serializeComposerTextWithPastes(wireTyped, clipboardPastes);
  };

  const executePrimaryAction = () => {
    switch (submitAction.type) {
      case "none":
        return;
      case "slash":
        executeSlash(submitAction.command);
        return;
      case "side": {
        const sideQuestion = serializeSubmitText(submitAction.question);
        if (onSide) {
          const accepted = onSide(sideQuestion);
          if (accepted !== false) {
            if (onChangeProp) {
              onChange("");
              clearComposerClipboardPastes();
            } else if (draftKey) {
              ownValueRef.current = "";
              clearStoreDraft(draftKey);
            } else {
              clearComposerClipboardPastes();
            }
          }
        } else {
          onChange("");
          toast.info("Open a thread to start a /side chat.");
        }
        return;
      }
      case "outcomes":
        onChange("");
        if (onOpenOutcomes) {
          onOpenOutcomes();
        } else {
          nav.push("/captains/outcomes");
        }
        return;
      case "steer": {
        // The message carries `@captain:ton618`, not the chip's display text (TON-186),
        // followed by any collapsed clipboard snippets verbatim (TON-220).
        const fullText = serializeSubmitText(submitAction.text, submitAction.intent);
        (onSteer ?? onSubmit)(fullText, {
          planMode: submitAction.planMode,
          skills: submitAction.skills,
          intent: submitAction.intent,
        });
        if (!isControlledPastes && !isStorePastes) setLocalClipboardPastes([]);
        return;
      }
      case "submit": {
        if (!hasValidModel) {
          toast.error("Select a model before sending.");
          return;
        }
        const fullText = serializeSubmitText(submitAction.text, submitAction.intent);
        onSubmit(fullText, {
          planMode: submitAction.planMode,
          skills: submitAction.skills,
          intent: submitAction.intent,
        });
        if (!isControlledPastes && !isStorePastes) setLocalClipboardPastes([]);
        return;
      }
    }
  };
  deferredSendRef.current = executePrimaryAction;

  const triggerPrimaryAction = () => {
    if (submitAction.type === "none") return;
    if (submitAction.type === "slash") {
      executeSlash(submitAction.command);
      return;
    }
    if (submitAction.type === "submit" && !hasValidModel) {
      toast.error("Select a model before sending.");
      return;
    }
    if (intake.hasProcessing) {
      intake.queueSend();
      return;
    }
    executePrimaryAction();
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    // IME composition guard
    if (event.nativeEvent.isComposing || event.keyCode === 229) {
      return;
    }

    // Cmd/Ctrl+Shift+V bypasses large-paste collapse so the user can paste raw text inline.
    if (isRawPasteShortcut(event)) {
      rawPasteUntilRef.current = Date.now() + RAW_PASTE_SHORTCUT_WINDOW_MS;
      return;
    }

    if (slashOpen) {
      const count = slashRows.length;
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
        const row = slashRows[Math.min(menuIndex, count - 1)];
        if (row) selectSlashRow(row);
        return;
      }
      if (event.key === "ArrowRight" && count > 0) {
        const row = slashRows[Math.min(menuIndex, count - 1)];
        if (row?.kind === "command" && row.command.submenu) {
          event.preventDefault();
          selectSlashRow(row);
          return;
        }
      }
      if (slashSubmenu && event.key === "ArrowLeft") {
        event.preventDefault();
        setSlashSubmenu(null);
        setMenuIndex(0);
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        if (slashSubmenu) {
          setSlashSubmenu(null);
          setMenuIndex(0);
        } else {
          setMenuDismissed(true);
        }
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
      // `@captain:` with nothing after it: Backspace backs out of the category (drops `captain:`).
      if (mentionCategory && event.key === "Backspace" && !mentionSearch) {
        event.preventDefault();
        setMentionCategory(null);
        return;
      }
      // Escape only closes the menu: what was typed (`@captain:ops`) stays as text.
      if (event.key === "Escape") {
        event.preventDefault();
        setMenuDismissed(true);
        return;
      }
    }

    if (deleteChip(event)) return;
    caretKeyRef.current = event.key === "ArrowLeft" || event.key === "ArrowRight" ? event.key : null;

    if (event.key === "Escape" && intake.isWaitingToSend) {
      event.preventDefault();
      intake.cancelQueuedSend();
      return;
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
    hasClipboardPastes,
  });
  const showRunningIndicator = shouldShowComposerRunningIndicator({
    isStreaming,
    primaryControl,
  });
  const hasVisibleAttachmentCards = React.useMemo(
    () =>
      intake.items.some(
        (item) => item.kind !== "skill" && !isMentionAttachmentKind(item.kind),
      ),
    [intake.items],
  );

  return (
    <div
      data-slot="composer-card"
      data-plan-mode={hasPlanText || undefined}
      data-side-mode={hasSideText || undefined}
      data-streaming={isStreaming || undefined}
      data-docked={docked || undefined}
      {...intake.dropZoneProps}
      className={cn(
        // TON-171 (owner-18): one 0.5px hairline on the card and a barely-there lift. Focus
        // darkens the hairline a step and lets the lift grow softly (no second ring), over
        // the fast duration on ease-out-quint; instant under reduced motion.
        "@container/composer relative flex flex-col rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-[var(--composer-surface,var(--card))] shadow-composer transition-[border-color,box-shadow] duration-fast ease-out-quint focus-within:border-(--focus-border) focus-within:shadow-(--sh-composer-focus) motion-reduce:transition-none",
        "max-sm:rounded-2xl",
        className,
      )}
    >
      {/* Hidden file picker for "+" attach button */}
      {onAddAttachment && (
        <AttachmentFileInput
          inputRef={intake.fileInputRef}
          onChange={intake.onFileInputChange}
        />
      )}

      {/* Subtle Drag & Drop Overlay (absolute — zero layout shift) */}
      {intake.isDraggingFiles && <AttachmentDropOverlay />}

      {/* Floating Slash Commands & Skills Popup */}
      {slashOpen && (
        <SlashMenu
          menuRef={slashMenuRef}
          rows={slashRows}
          highlighted={Math.min(menuIndex, Math.max(0, slashRows.length - 1))}
          submenuTitle={slashSubmenu === "model" ? "Model" : slashSubmenu === "reasoning" ? "Reasoning" : undefined}
          onHighlight={setMenuIndex}
          onSelect={selectSlashRow}
          onBack={() => {
            setSlashSubmenu(null);
            setMenuIndex(0);
            textareaRef.current?.focus();
          }}
        />
      )}

      {mentionHover && !mentionOpen && !slashOpen && (
        <MentionHoverCard
          attachment={mentionHover.att}
          anchor={mentionHover.rect}
          onMouseEnter={() => {
            cardHovered.current = true;
            window.clearTimeout(mentionHoverTimer.current);
          }}
          onMouseLeave={() => {
            cardHovered.current = false;
            setMentionHover(null);
          }}
        />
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
          onBack={() => setMentionCategory(null)}
        />
      )}

      {/* Attachments: 48px rounded image thumbnails + file/mention chips */}
      <ComposerAttachmentStrip
        items={intake.items}
        onRemove={canRemoveAttachments ? intake.remove : undefined}
        onRetry={intake.retry}
        onPreview={openLightbox}
      />

      {/* Collapsed large plain-text pastes: compact Clipboard (N lines) chips */}
      <ClipboardPasteStrip
        pastes={clipboardPastes}
        onExpand={canRemoveClipboardPastes ? handleExpandClipboardPaste : undefined}
        onRemove={canRemoveClipboardPastes ? handleRemoveClipboardPaste : undefined}
        className={hasVisibleAttachmentCards ? "px-3.5 pt-2" : "px-3.5 pt-2.5"}
      />

      {/* Editable textarea with pixel-aligned inline color/underline syntax highlight. The box
          eases to the textarea's new height as lines are added or cleared (TON-161). */}
      <AutoHeight innerClassName="relative">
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
            {segments.map((seg, idx) => {
              const chipAttachment =
                seg.kind === "mention" ? attachments.find((a) => a.id === seg.attachmentId) : undefined;
              return seg.kind === "text" ? (
                <React.Fragment key={idx}>{seg.text}</React.Fragment>
              ) : seg.kind === "mention" && chipAttachment ? (
                <ComposerMentionChip
                  key={idx}
                  text={seg.text}
                  kind={seg.mentionKind}
                  attachment={chipAttachment}
                  tokenIndex={idx}
                  hovered={hoveredTokenIndex === idx}
                />
              ) : (
                <span
                  key={idx}
                  data-token-index={idx}
                  data-token-kind={seg.kind}
                  className={cn(
                    (seg.kind === "plan" || seg.kind === "outcomes") && "text-token-plan",
                    seg.kind === "btw" && "text-token-btw",
                    seg.kind === "skill" && "text-token-skill",
                    hoveredTokenIndex === idx &&
                      "underline decoration-[1.5px] underline-offset-[3px]",
                  )}
                >
                  {seg.text}
                </span>
              );
            })}
            {value.endsWith("\n") ? "​" : null}
          </div>
        )}

        <textarea
          ref={textareaRef}
          rows={1}
          value={value}
          onChange={handleInputChange}
          onPaste={intake.onPaste}
          onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
          onMouseMove={handleTextareaMouseMove}
          onMouseLeave={() => {
            if (hoveredTokenIndex !== null) setHoveredTokenIndex(null);
            window.clearTimeout(mentionHoverTimer.current);
            mentionHoverTimer.current = window.setTimeout(() => {
              if (!cardHovered.current) setMentionHover(null);
            }, 160);
          }}
          onSelect={(e) => {
            const pos = snapCaretOutOfChip(e.currentTarget);
            setCaretPos(pos);
            lastSelectionRef.current = {
              start: e.currentTarget.selectionStart ?? pos,
              end: e.currentTarget.selectionEnd ?? pos,
            };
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
      </AutoHeight>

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
                    onClick={intake.openFilePicker}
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

          {sideThread ? (
            <span
              data-slot="composer-harness-locked"
              title={`${HARNESS_META[harness]?.label ?? "Agent"} · same as the main thread. Read-only: it can look and answer, not change files.`}
              className="inline-flex h-7 shrink-0 items-center gap-1.5 pr-1 pl-1.5 text-muted-foreground-2"
            >
              <HarnessLogo harness={harness} size={15} />
              <span className="text-[11.5px] whitespace-nowrap @max-[300px]/composer:hidden">Read-only</span>
            </span>
          ) : (
            <MemoHarnessMenu harness={harness} target={target} onSelect={handleHarnessSelect} />
          )}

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

        {/* Right Controls: context ring + primary action. While a turn runs: Stop with an empty
            input; with a steer typed, Send plus the pixel loader beside it, so the composer always
            says the turn is live (TON-138). The loader is not a button: a mistap next to Send
            must never cancel the turn. */}
        <div className="flex shrink-0 items-center gap-1.5">
          <MemoContextUsageButton
            threadId={resolvedThreadId}
            onCompact={onCompact ? stableCompact : undefined}
          />

          {showRunningIndicator && (
            <span
              data-slot="composer-running-indicator"
              title="Working. Your message steers without interrupting"
              className="inline-flex size-7 shrink-0 items-center justify-center text-muted-foreground-1"
            >
              <DotGridLoader size={11} label="Working" />
            </span>
          )}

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
                    disabled={!canSend && !intake.isWaitingToSend}
                    onClick={
                      intake.isWaitingToSend ? intake.cancelQueuedSend : triggerPrimaryAction
                    }
                    aria-label={
                      intake.isWaitingToSend
                        ? "Preparing attachments to send"
                        : hasSideText
                          ? "Open side chat"
                          : isStreaming
                            ? "Send without interrupting"
                            : "Send message"
                    }
                    data-slot="composer-send-button"
                    data-preparing={intake.isWaitingToSend || undefined}
                    className={cn(
                      // TON-171: no black fill. Ready = a white plate with a hairline; idle = muted.
                      "inline-flex size-7 items-center justify-center rounded-full border-[0.5px] transition-[color,background-color,border-color,box-shadow] duration-100 outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
                      canSend || intake.isWaitingToSend
                        ? "cursor-pointer border-[0.5px] border-border-2 bg-button text-foreground shadow-plate hover:bg-button-hover"
                        : "cursor-not-allowed border-transparent bg-secondary text-muted-foreground-3",
                    )}
                  />
                }
              >
                {intake.isWaitingToSend ? (
                  <DotGridLoader size={12} label="Preparing attachments" />
                ) : (
                  <ArrowUp className="size-4" />
                )}
              </TooltipTrigger>
              <TooltipContent side="top">
                <span className="inline-flex items-center gap-1">
                  <span>
                    {intake.isWaitingToSend
                      ? "Preparing attachments… (click or Esc to cancel)"
                      : hasSideText
                        ? "Open side chat (/side)"
                        : requiresModel && !hasValidModel
                          ? "Select a model to send"
                          : isStreaming
                            ? "Steer without interrupting"
                            : enterToSend
                              ? "Send"
                              : "Send (Cmd+Enter)"}
                  </span>
                  {!intake.isWaitingToSend && !(requiresModel && !hasValidModel) && (
                    <CornerDownLeft className="size-3" />
                  )}
                </span>
              </TooltipContent>
            </Tooltip>
          )}
        </div>
      </div>

      <AttachmentLightbox
        attachment={lightboxItem}
        onClose={closeLightbox}
        onRemove={canRemoveAttachments ? intake.remove : undefined}
      />
    </div>
  );
}
