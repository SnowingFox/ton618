import * as React from "react";
import { useParams } from "react-router-dom";
import {
  NO_PASTED,
  mapTyped,
  messageOf,
  movePasted,
  useComposerStore,
  useModels,
  useThemeStore,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
  type PermissionMode,
  type TurnAttachment,
  type TurnReplyRef,
} from "@ton618/core";
import { cn, toast } from "@ton618/ui";
import {
  clampEffort,
  findModelEntry,
  isModelCompatible,
  isModelSelectable,
  pickCompatibleModel,
  unpickableReason,
} from "../model-picker/model-compat";
import { useNavigation } from "../navigation";
import { useAttachmentIntake } from "./attachment-intake";
import type { ComposerAttachmentItem } from "./attachments";
import {
  AttachmentDropOverlay,
  AttachmentFileInput,
  AttachmentLightbox,
  ComposerAttachmentStrip,
} from "./composer-attachments";
import { ComposerEditorSurface } from "./composer-editor-surface";
import { ComposerReplyShell, useComposerReply } from "./composer-reply-banner";
import {
  hasLeadingPlanToken,
  prependLeadingPlanToken,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
  shouldShowComposerRunningIndicator,
  stripLeadingPlanToken,
  type ComposerSubmitAction,
  type ComposerSubmitMeta,
} from "./composer-logic";
import { ComposerToolbar } from "./composer-toolbar";
import { MentionMenu } from "./mention-menu";
import { toDisplayText, toWireText } from "./mention-tokens";
import { ComposerCardRow, UnsavedDraftNote } from "./pasted-card";
import { SlashMenu } from "./slash-menu";
import { useComposerMenus } from "./use-composer-menus";
import { inOrder, useInputCaret, usePastedDraft } from "./use-pasted-draft";
import { useStableCallback } from "./use-stable-callback";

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
  /** Open a side chat via `/side <question>` (or `/btw`); it takes the draft out of the composer. */
  onSide?: (question: string) => void;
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
  fileTargetId?: string;
  /** The folder for `@` files and skills. null: it isn't known, so neither is asked for (TON-367). */
  cwd?: string | null;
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
  /** Controlled reply target; omit to read per-thread `replyToByThread` from `useComposerStore`. */
  replyTo?: TurnReplyRef | null;
  onClearReplyTo?: () => void;
  autoFocus?: boolean;
  /**
   * A side thread's composer (TON-163): the harness is its parent's and can't change, the turn
   * is read-only, and there is no plan mode or `/side` inside it. Shows the harness logo with a
   * quiet "Read-only" hint instead of the harness menu.
   */
  sideThread?: boolean;
  /** The harness shows as fixed (no menu): a crew thread opened beside its captain (TON-349). */
  harnessLocked?: boolean;
  /**
   * Render the context-window ring inside the composer toolbar. Defaults to `true` (used by side
   * threads and non-captain threads whose usage lives in the header); captains and workstreams
   * pass `false` because `ComposerFooterStrip` renders the ring beside their token usage (TON-318).
   */
  showContextUsage?: boolean;
  className?: string;
}

type SendAction = Extract<ComposerSubmitAction, { type: "steer" | "submit" }>;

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
  fileTargetId,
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
  replyTo: replyToProp,
  onClearReplyTo,
  autoFocus = false,
  sideThread = false,
  harnessLocked = false,
  showContextUsage = true,
  className,
}: ComposerCardProps): React.JSX.Element {
  const { threadId: routeThreadId } = useParams<{ threadId?: string }>();
  const resolvedThreadId = threadId !== undefined ? threadId : routeThreadId;
  const replyKey = resolvedThreadId || draftKey || null;
  const nav = useNavigation();
  const enterToSend = useThemeStore((s) => s.enterToSend);
  const favorites = useComposerStore((s) => s.favorites);
  const modelsQuery = useModels();
  const models = modelsQuery.data;
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
  const cardRef = React.useRef<HTMLDivElement>(null);
  const { replyTo, clearReply } = useComposerReply(replyKey, textareaRef, replyToProp, onClearReplyTo);

  const [caretPos, setCaretPos] = React.useState(0);
  const [lightboxId, setLightboxId] = React.useState<string | null>(null);
  const openLightbox = React.useCallback(
    (item: ComposerAttachmentItem) => setLightboxId(item.id),
    [],
  );
  const closeLightbox = React.useCallback(() => setLightboxId(null), []);
  const deferredSendRef = React.useRef<() => void>(() => undefined);

  // ---- File / Image Attachments (shared optimistic parallel pipeline) -----
  const intake = useAttachmentIntake({
    attachments,
    onAdd: onAddAttachment,
    onRemove: onRemoveAttachment,
    onDeferredSend: () => deferredSendRef.current(),
    focusInput: () => textareaRef.current?.focus(),
    // Not the draft key: a new thread's changes once its workspace loads, mid-upload.
    scopeKey: resolvedThreadId ?? "__default__",
  });
  const { draft, typed, display, pasteTokens, edit, setDisplay, ...pasted } = usePastedDraft(draftKey, intake.cancelQueuedSend);
  const value = valueProp ?? display;
  const activePasteTokens = valueProp === undefined ? pasteTokens : [];
  /** The last text this card wrote: any other value came from outside (a rewind, a restore). */
  const ownValueRef = React.useRef<string | undefined>(undefined);
  const onChange = React.useCallback(
    (next: string, caret?: number): number | undefined => {
      ownValueRef.current = next;
      if (onChangeProp) { onChangeProp(next); return undefined; }
      return setDisplay(next, caret);
    },
    [onChangeProp, setDisplay],
  );
  const lightboxItem = lightboxId ? intake.items.find((item) => item.id === lightboxId) ?? null : null;
  const canRemoveAttachments = Boolean(onRemoveAttachment || onAddAttachment);
  const effectiveCwd = cwd === null ? null : cwd || target?.defaultCwd;

  const hasUploadAttachments = React.useMemo(
    () => attachments.some((att) => att.kind === "image" || att.kind === "file") || intake.hasProcessing,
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
    const pick = pickCompatibleModel(
      pool,
      harness,
      { modelKey, routeId },
      favorites,
    );
    if (pick && (pick.key !== modelKey || pick.routeId !== routeId)) {
      applyModel(pick);
    }
  }, [
    models,
    harness,
    modelKey,
    routeId,
    favorites,
    applyModel,
    resolvedThreadId,
  ]);

  const { focusAt: focusInputAt, clearPending: clearPendingCaret } = useInputCaret(textareaRef, value, {
    onCaret: setCaretPos,
  });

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
      onChange(next, 0);
      if (document.activeElement === textareaRef.current) {
        focusInputAt(0);
      }
    }
  }, [planMode, resolvedThreadId, value, onChange, focusInputAt]);

  const menus = useComposerMenus({
    value,
    onChange,
    caretPos,
    setCaretPos,
    textareaRef,
    focusInputAt,
    resolvedThreadId,
    target,
    fileTargetId,
    effectiveCwd,
    harness,
    models,
    modelKey,
    routeId,
    effort,
    fastMode,
    planMode,
    sideThread,
    attachments,
    pasteTokens: activePasteTokens,
    onRemovePaste: pasted.removeCard,
    onAddAttachment,
    onRemoveAttachment,
    applyModel,
    onEffortChange,
    onFastModeChange,
    onPlanModeChange,
    onCompact,
    onClear,
    clearIntake: intake.clear,
    prevPlanModeRef,
  });

  const hasPlanText = hasLeadingPlanToken(valueProp ?? typed);
  const planActive = planMode || hasPlanText;

  // A draft put back in the composer from outside (a rewind, a failed send) holds the sent
  // `@captain:ton618` tokens: show them as chips again. Never while typing: a half-typed `@op`
  // must stay text.
  React.useEffect(() => {
    if (value === ownValueRef.current) return;
    ownValueRef.current = value;
    if (!value.includes("@") || menus.mentionTokens.size === 0) return;
    const display = toDisplayText(value, attachments);
    if (display === value) return;
    ownValueRef.current = display;
    if (onChangeProp) onChangeProp(display);
    else edit((d) => mapTyped(d, (text) => toDisplayText(text, attachments)));
  }, [value, attachments, menus.mentionTokens, onChangeProp, edit]);

  const handleInputChange = (event: React.ChangeEvent<HTMLTextAreaElement>) => {
    clearPendingCaret();
    const next = event.target.value;
    if (intake.isWaitingToSend) intake.cancelQueuedSend();
    if (menus.mentionTokens.size > 0) menus.pruneMentions(next);
    const caret = event.target.selectionStart ?? next.length;
    const restored = onChange(next, caret);
    menus.syncPlanModeFromText(next);
    if (restored !== undefined) focusInputAt(restored);
    else setCaretPos(caret);
    menus.setMenuDismissed(false);
  };

  const showAsText = useStableCallback((id: string) => { menus.setMenuDismissed(true); focusInputAt(pasted.showAsText(id)); });
  const removePaste = useStableCallback((id: string) => focusInputAt(pasted.removeCard(id)));
  const handleCut = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const caretAfter = pasted.onCut(event);
    if (caretAfter !== undefined) focusInputAt(caretAfter);
  };
  const handlePaste = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const caretAfter = pasted.onPaste(event);
    if (caretAfter !== undefined) { menus.setMenuDismissed(true); focusInputAt(caretAfter); }
    intake.onPaste(event);
  };

  /** What is sent: every pasted text at its place, and `@captain:ton618` for its chip (TON-186). */
  const message = React.useMemo(() => {
    const written = valueProp === undefined ? draft : { text: valueProp, pasted: NO_PASTED };
    return messageOf(mapTyped(inOrder(written), (text) => toWireText(text, attachments)));
  }, [draft, valueProp, attachments]);

  const submitAction = React.useMemo(
    () =>
      resolveComposerSubmitAction({
        value: message.text,
        isStreaming,
        hasAttachments: hasUploadAttachments,
        availableSkills: menus.availableSkills,
      }),
    [message.text, isStreaming, hasUploadAttachments, menus.availableSkills],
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

  const metaOf = ({ text, planMode, skills, intent }: SendAction): ComposerSubmitMeta => ({
    planMode, skills, intent, pasted: movePasted(message, text, 0),
  });

  const executePrimaryAction = () => {
    switch (submitAction.type) {
      case "none":
        return;
      case "slash":
        menus.executeSlash(submitAction.command);
        return;
      case "side":
        // It takes the draft itself, or leaves it: another side thread is still being created.
        if (onSide) {
          onSide(submitAction.question);
        } else {
          onChange("");
          toast.info("Open a thread to start a /side chat.");
        }
        return;
      case "outcomes":
        onChange("");
        if (onOpenOutcomes) {
          onOpenOutcomes();
        } else {
          nav.push("/captains/outcomes");
        }
        return;
      case "steer":
        (onSteer ?? onSubmit)(submitAction.text, metaOf(submitAction));
        return;
      case "submit":
        if (!hasValidModel) {
          toast.error("Select a model before sending.");
          return;
        }
        onSubmit(submitAction.text, metaOf(submitAction));
        return;
    }
  };
  deferredSendRef.current = executePrimaryAction;

  const triggerPrimaryAction = () => {
    if (submitAction.type === "none" || !pasted.checkComplete()) return;
    if (submitAction.type === "slash") {
      menus.executeSlash(submitAction.command);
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
    const undoCaret = pasted.onKeyDown(event);
    if (undoCaret !== undefined) focusInputAt(undoCaret);
    if (event.defaultPrevented) return;
    // IME composition guard
    if (event.nativeEvent.isComposing || event.keyCode === 229) {
      return;
    }
    if (menus.handleMenuKeyDown(event)) return;
    if (menus.deleteChip(event)) return;
    menus.caretKeyRef.current =
      event.key === "ArrowLeft" || event.key === "ArrowRight"
        ? event.key
        : null;

    if (event.key === "Escape" && intake.isWaitingToSend) {
      event.preventDefault();
      intake.cancelQueuedSend();
      return;
    }

    if (event.key === "Escape" && replyTo && !message.text) {
      event.preventDefault();
      clearReply();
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
    value: message.text,
    hasAttachments: hasUploadAttachments,
  });
  const showRunningIndicator = shouldShowComposerRunningIndicator({
    isStreaming,
    primaryControl,
  });

  const card = (
    <div
      ref={cardRef}
      data-slot="composer-card"
      data-plan-mode={hasPlanText || undefined}
      data-side-mode={menus.hasSideText || undefined}
      data-streaming={isStreaming || undefined}
      data-docked={docked || undefined}
      {...intake.dropZoneProps}
      className={cn(
        // The same flat edge as every card, focused or not: the caret says where typing goes.
        "@container/composer relative flex flex-col rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-[var(--composer-surface,var(--card))] shadow-card",
        "max-sm:rounded-2xl",
        !replyTo && className,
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
      {menus.slashOpen && (
        <SlashMenu
          {...menus.menuProps}
          anchorRef={cardRef}
          rows={menus.slashRows}
          submenuTitle={
            menus.slashSubmenu === "model"
              ? "Model"
              : menus.slashSubmenu === "reasoning"
                ? "Reasoning"
                : undefined
          }
          onSelect={menus.selectSlashRow}
          onBack={() => {
            menus.setSlashSubmenu(null);
            menus.setMenuIndex(0);
            textareaRef.current?.focus();
          }}
        />
      )}

      {/* Floating categorized @ mention menu */}
      {menus.mentionOpen && (
        <MentionMenu
          {...menus.menuProps}
          anchorRef={cardRef}
          rows={menus.mentionRows}
          category={menus.mentionCategory}
          loading={menus.mentionLoading}
          fileNotice={menus.fileNotice}
          onSelectRow={menus.selectMentionRow}
          onBack={() => menus.setMentionCategory(null)}
        />
      )}

      {/* Attachments: image thumbnails and file cards above the input; large pastes live inline. */}
      <ComposerCardRow>
        <ComposerAttachmentStrip
          items={intake.items}
          onRemove={canRemoveAttachments ? intake.remove : undefined}
          onRetry={intake.retry}
          onPreview={openLightbox}
          className="contents"
        />
        {pasted.unsaved && <UnsavedDraftNote />}
      </ComposerCardRow>

      <ComposerEditorSurface
        textareaRef={textareaRef}
        value={value}
        placeholder={effectivePlaceholder}
        autoFocus={autoFocus}
        attachments={attachments}
        pasteTokens={activePasteTokens}
        onExpandPaste={showAsText}
        onRemovePaste={removePaste}
        segments={menus.segments}
        hasHighlightedTokens={menus.hasHighlightedTokens}
        menusOpen={menus.mentionOpen || menus.slashOpen}
        onChange={handleInputChange}
        onCopy={pasted.onCopy}
        onCut={handleCut}
        onPaste={handlePaste}
        onSelect={(el) => setCaretPos(menus.snapCaretOutOfChip(el))}
        onKeyDown={handleKeyDown}
      />

      <ComposerToolbar
        canAttach={Boolean(onAddAttachment)}
        onOpenFilePicker={intake.openFilePicker}
        planActive={planActive}
        onExitPlanMode={menus.exitPlanMode}
        sideThread={sideThread}
        harnessLocked={harnessLocked}
        harness={harness}
        target={target}
        onHarnessSelect={handleHarnessSelect}
        modelKey={modelKey}
        routeId={routeId}
        effort={effort}
        fastMode={fastMode}
        onSelectModel={stableSelectModel}
        onEffortChange={stableEffortChange}
        onFastModeChange={stableFastModeChange}
        resolvedThreadId={resolvedThreadId}
        onCompact={onCompact ? stableCompact : undefined}
        showContextUsage={showContextUsage}
        showRunningIndicator={showRunningIndicator}
        primaryControl={primaryControl}
        onCancel={onCancel}
        canSend={canSend}
        isWaitingToSend={intake.isWaitingToSend}
        onCancelQueuedSend={intake.cancelQueuedSend}
        onTriggerPrimaryAction={triggerPrimaryAction}
        hasSideText={menus.hasSideText}
        isStreaming={isStreaming}
        requiresModel={requiresModel}
        hasValidModel={hasValidModel}
        enterToSend={enterToSend}
      />

      <AttachmentLightbox
        attachment={lightboxItem}
        onClose={closeLightbox}
        onRemove={canRemoveAttachments ? intake.remove : undefined}
      />
    </div>
  );

  if (!replyTo) return card;

  return (
    <ComposerReplyShell replyTo={replyTo} onClear={clearReply} className={className}>
      {card}
    </ComposerReplyShell>
  );
}
