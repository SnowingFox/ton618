import * as React from "react";
import {
  useTargetSkills,
  type EffortLevel,
  type ExecutionTarget,
  type HarnessId,
  type ModelCatalogEntry,
  type SkillEntry,
  type TurnAttachment,
} from "@ton618/core";
import { useNavigation } from "../navigation";
import {
  filterSkills,
  filterSlashCommands,
  getActiveMentionToken,
  getActiveSlashToken,
  hasLeadingPlanToken,
  hasLeadingSideToken,
  mentionTokensFromAttachments,
  pruneMentionAttachments,
  splitMentionSegments,
  stripLeadingPlanToken,
  tokenizeComposerText,
  type ComposerTextSegment,
  type SlashCommandItem,
  type SlashMenuEntry,
} from "./composer-logic";
import {
  buildSlashMenuRows,
  handleComposerMenuKey,
  type SlashSubmenu,
} from "./composer-menu-rows";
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
import { loadRecentMentions, rememberMention } from "./recent-mentions";
import { splitPasteSegments, type InlinePasteToken } from "./paste-tokens";
import type { SlashRow } from "./slash-menu";
import { useMentionEntities } from "./use-mention-entities";

export interface UseComposerMenusParams {
  value: string;
  /** `caret`: nothing behind it was changed. */
  onChange: (next: string, caret?: number) => void;
  caretPos: number;
  setCaretPos: (pos: number) => void;
  textareaRef: React.RefObject<HTMLTextAreaElement | null>;
  focusInputAt: (pos: number) => void;
  resolvedThreadId?: string | null;
  target?: ExecutionTarget;
  fileTargetId?: string;
  /** null: the thread's folder isn't known. */
  effectiveCwd?: string | null;
  harness: HarnessId;
  models?: readonly ModelCatalogEntry[];
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  planMode: boolean;
  sideThread: boolean;
  attachments: readonly TurnAttachment[];
  pasteTokens?: readonly InlinePasteToken[];
  onRemovePaste?: (id: string) => void;
  onAddAttachment?: (attachment: TurnAttachment) => void;
  onRemoveAttachment?: (id: string) => void;
  applyModel: (entry: ModelCatalogEntry) => void;
  onEffortChange: (effort: EffortLevel) => void;
  onFastModeChange: (fastMode: boolean) => void;
  onPlanModeChange: (planMode: boolean) => void;
  onCompact?: () => void;
  onClear?: () => void;
  clearIntake: () => void;
  prevPlanModeRef: React.MutableRefObject<boolean>;
}

export function useComposerMenus({
  value,
  onChange,
  caretPos,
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
  pasteTokens = [],
  onRemovePaste,
  onAddAttachment,
  onRemoveAttachment,
  applyModel,
  onEffortChange,
  onFastModeChange,
  onPlanModeChange,
  onCompact,
  onClear,
  clearIntake,
  prevPlanModeRef,
}: UseComposerMenusParams) {
  const nav = useNavigation();
  const [menuIndex, setMenuIndex] = React.useState(0);
  const [menuDismissed, setMenuDismissed] = React.useState(false);
  const [slashSubmenu, setSlashSubmenu] = React.useState<SlashSubmenu>(null);
  const [recentMentions, setRecentMentions] = React.useState<MentionEntity[]>(
    () => loadRecentMentions(),
  );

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

  // The category is part of the text (TON-186): `@captain:ton` lists captains matching `ton`,
  // and picking "Captains" in the menu writes `captain:` after the `@`.
  const mentionQuery = React.useMemo(
    () => (mentionToken ? parseMentionQuery(mentionToken.query) : null),
    [mentionToken],
  );
  const mentionCategory: MentionCategoryId | null =
    mentionQuery?.category ?? null;
  const mentionSearch = mentionQuery?.query ?? "";

  const mentionData = useMentionEntities({
    open: Boolean(mentionToken),
    category: mentionCategory,
    query: mentionSearch,
    threadId: resolvedThreadId,
    targetId: target?.id,
    fileTargetId: fileTargetId ?? target?.id,
    cwd: effectiveCwd,
    harness,
  });

  const skillsQuery = useTargetSkills(target?.id, effectiveCwd ?? undefined, harness, {
    enabled: Boolean(target?.id) && effectiveCwd !== null,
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
    () =>
      splitPasteSegments(
        splitMentionSegments(
          tokenizeComposerText(value, knownSkillNames),
          mentionTokens,
        ),
        pasteTokens,
      ),
    [value, knownSkillNames, mentionTokens, pasteTokens],
  );
  const hasHighlightedTokens = React.useMemo(
    () => segments.some((seg) => seg.kind !== "text"),
    [segments],
  );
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
    [
      mentionToken,
      mentionSearch,
      mentionCategory,
      mentionData.entities,
      recentMentions,
    ],
  );
  const mentionLoading = Boolean(
    mentionToken &&
      (mentionCategory
        ? mentionData.loading[mentionCategory]
        : mentionSearch.trim() &&
          Object.values(mentionData.loading).some(Boolean)),
  );

  React.useEffect(() => {
    if (!slashToken) setSlashSubmenu(null);
  }, [slashToken]);

  const slashRows = React.useMemo<SlashRow[]>(
    () =>
      buildSlashMenuRows({
        slashSubmenu,
        slashQuery: slashToken?.query,
        models,
        harness,
        modelKey,
        routeId,
        effort,
        slashEntries,
      }),
    [
      slashSubmenu,
      slashToken?.query,
      models,
      harness,
      modelKey,
      routeId,
      effort,
      slashEntries,
    ],
  );

  const slashOpen = Boolean(slashToken && (slashRows.length > 0 || slashSubmenu));
  const mentionOpen = Boolean(mentionToken);

  React.useEffect(() => {
    setMenuIndex(0);
  }, [slashToken?.query, mentionSearch, mentionCategory, slashSubmenu]);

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
        clearIntake();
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
    if (next !== value) onChange(next, 0);
    prevPlanModeRef.current = false;
    if (planMode) onPlanModeChange(false);
    focusInputAt(0);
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

  const pruneMentions = (text: string, removedId?: string) => {
    if (!onRemoveAttachment) return;
    const kept = new Set(
      pruneMentionAttachments(text, attachments, removedId).map((a) => a.id),
    );
    for (const att of attachments) {
      if (!kept.has(att.id)) onRemoveAttachment(att.id);
    }
  };

  /** An atomic chip (mention or inline paste) the caret touches from the given side. */
  const chipAt = (pos: number, side: "before" | "after") =>
    segments.find(
      (seg): seg is Extract<ComposerTextSegment, { kind: "mention" | "paste" }> =>
        ((seg.kind === "mention" && Boolean(seg.attachmentId)) || seg.kind === "paste") &&
        (side === "before" ? seg.end === pos : seg.start === pos),
    );

  /** Backspace/Delete next to a chip removes the whole chip (it is one token, not letters). */
  const deleteChip = (
    event: React.KeyboardEvent<HTMLTextAreaElement>,
  ): boolean => {
    if (event.key !== "Backspace" && event.key !== "Delete") return false;
    if (event.metaKey || event.ctrlKey || event.altKey) return false;
    const el = event.currentTarget;
    if (el.selectionStart !== el.selectionEnd) return false;
    const seg = chipAt(
      el.selectionStart,
      event.key === "Backspace" ? "before" : "after",
    );
    if (!seg) return false;
    event.preventDefault();
    if (seg.kind === "paste") {
      onRemovePaste?.(seg.pasteId);
      focusInputAt(seg.start);
      return true;
    }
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
    const seg = segments.find(
      (s) =>
        ((s.kind === "mention" && Boolean(s.attachmentId)) || s.kind === "paste") &&
        pos > s.start &&
        pos < s.end,
    );
    if (!seg) return pos;
    const targetPos =
      key === "ArrowLeft"
        ? seg.start
        : key === "ArrowRight"
          ? seg.end
          : pos - seg.start < seg.end - pos
            ? seg.start
            : seg.end;
    el.setSelectionRange(targetPos, targetPos);
    return targetPos;
  };

  const handleMenuKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) =>
    handleComposerMenuKey({
      event,
      slashOpen,
      slashRows,
      slashSubmenu,
      mentionOpen,
      mentionRows,
      mentionCategory,
      mentionSearch,
      menuIndex,
      setMenuIndex,
      setSlashSubmenu,
      setMenuDismissed,
      selectSlashRow,
      selectMentionRow,
      setMentionCategory,
    });

  return {
    availableSkills,
    mentionTokens,
    segments,
    hasHighlightedTokens,
    hasSideText,
    mentionCategory,
    mentionRows,
    mentionLoading,
    fileNotice: mentionData.fileNotice,
    mentionOpen,
    slashSubmenu,
    setSlashSubmenu,
    slashRows,
    slashOpen,
    /** What both menus take. */
    menuProps: {
      highlighted: Math.min(menuIndex, Math.max(0, (slashOpen ? slashRows : mentionRows).length - 1)),
      /** Changes with what the open menu lists: the text after `@` or `/`, or the submenu. */
      listKey: `${slashSubmenu ?? ""}/${slashToken?.query ?? mentionToken?.query ?? ""}`,
      onHighlight: setMenuIndex,
      onDismiss: () => setMenuDismissed(true),
    },
    setMenuIndex,
    setMenuDismissed,
    executeSlash,
    exitPlanMode,
    selectSlashRow,
    setMentionCategory,
    selectMentionRow,
    syncPlanModeFromText,
    pruneMentions,
    deleteChip,
    caretKeyRef,
    snapCaretOutOfChip,
    handleMenuKeyDown,
  };
}
