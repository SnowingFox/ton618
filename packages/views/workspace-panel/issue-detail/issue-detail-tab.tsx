import * as React from "react";
import {
  Check,
  ChevronDown,
  Copy,
  ExternalLink,
  Link2,
  MoreHorizontal,
  Play,
  Trash2,
  Users,
} from "lucide-react";
import {
  useCaptainCrew,
  useCaptains,
  useDeleteIssue,
  useIssue,
  usePlatform,
  type Issue,
} from "@ton618/core";
import {
  Pressable, DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { captainRoutePath } from "../../navigation";
import { issueNeedsYou } from "../issue-model";
import {
  AssigneePicker,
  BotAvatar,
  PanelIconButton,
  type BotIdentity,
} from "../issue-primitives";
import { DeleteIssueQuestion } from "./delete-issue-question";
import { IssueActivity } from "./issue-activity";
import { IssueAskCard } from "./issue-ask-card";
import { IssueCommentComposer } from "./issue-comment-composer";
import { IssueDescription } from "./issue-description";
import { IssueDetailSkeleton } from "./issue-detail-skeleton";
import { IssueProperties, useIssuePatch } from "./issue-properties";
import { IssueSubIssues } from "./issue-sub-issues";
import { IssueWorkstreamSection } from "./issue-workstream-section";
import { PanelScrollArea } from "../panel-scroll-area";

export interface IssueDetailTabProps {
  issueIdOrCode: string;
  /** The panel's bot (or null for ordinary threads). */
  bot: BotIdentity | null;
  onOpenIssue: (issue: Issue) => void;
  onClose: () => void;
  onSpawnCrew: (issue: Issue) => void;
  spawningIssueId: string | null;
  /**
   * Offer "Add sub-issue" (TON-338). The thread right panel creates no issues and passes false;
   * the /issues page keeps the default. Editing this issue, asks and comments are unaffected.
   */
  allowCreate?: boolean;
}

function TitleEditor({ issue }: { issue: Issue }) {
  const { patch } = useIssuePatch(issue);
  const [editing, setEditing] = React.useState(false);
  const [draft, setDraft] = React.useState(issue.title);
  React.useEffect(() => {
    if (!editing) setDraft(issue.title);
  }, [issue.title, editing]);

  const commit = () => {
    const next = draft.trim();
    setEditing(false);
    if (next && next !== issue.title) patch({ title: next });
    else setDraft(issue.title);
  };

  if (editing) {
    return (
      <textarea
        autoFocus
        value={draft}
        rows={1}
        onChange={(e) => setDraft(e.target.value.replace(/\n/g, " "))}
        onFocus={(e) => e.currentTarget.select()}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            commit();
          }
          if (e.key === "Escape") {
            e.preventDefault();
            setDraft(issue.title);
            setEditing(false);
          }
        }}
        aria-label="Issue title"
        className="field-sizing-content w-full resize-none rounded-md bg-transparent text-display-sm font-semibold tracking-[-0.02em] text-foreground outline-none ring-1 ring-border-2 focus-visible:ring-border-3"
      />
    );
  }
  return (
    <h2
      onClick={() => setEditing(true)}
      className="cursor-text rounded-md text-display-sm font-semibold tracking-[-0.02em] break-words text-foreground transition-colors hover:bg-secondary/40"
      title="Click to edit"
    >
      {issue.title}
    </h2>
  );
}

export function IssueDetailTab({
  issueIdOrCode,
  bot,
  onOpenIssue,
  onClose,
  onSpawnCrew,
  spawningIssueId,
  allowCreate = true,
}: IssueDetailTabProps): React.JSX.Element {
  const platform = usePlatform();
  const detailQuery = useIssue(issueIdOrCode);
  const deleteIssue = useDeleteIssue();
  const [askedAbout, setAskedAbout] = React.useState<string | null>(null); // the issue that the open question is about
  const detail = detailQuery.data;
  const issue = detail?.issue;
  const { patch } = useIssuePatch(issue);

  const ownerBotId = issue?.captainId ?? bot?.id;
  const crewQuery = useCaptainCrew(ownerBotId, { enabled: Boolean(ownerBotId) });
  const crew = crewQuery.data ?? [];
  const captainsQuery = useCaptains();
  const bots = React.useMemo<BotIdentity[]>(
    () =>
      (captainsQuery.data ?? []).map((c) => ({
        id: c.id,
        name: c.title || "Captain",
        avatar: c.captainAvatar,
      })),
    [captainsQuery.data],
  );
  const botsById = React.useMemo(() => new Map(bots.map((b) => [b.id, b])), [bots]);
  const ownerBot: BotIdentity | null =
    (ownerBotId && botsById.get(ownerBotId)) || (bot && bot.id === ownerBotId ? bot : null);

  const [addingSub, setAddingSub] = React.useState(false);
  React.useEffect(() => setAddingSub(false), [issueIdOrCode]);

  if (detailQuery.error && !detail) {
    return (
      <div className="flex flex-col items-start gap-2 px-4 py-4">
        <p className="text-caption text-foreground/85">Couldn&apos;t load {issueIdOrCode}.</p>
        <p className="text-micro text-muted-foreground-2">
          {detailQuery.error.message || "The issue may have been deleted."}
        </p>
        <Pressable
          type="button"
          onClick={onClose}
          className="mt-1 inline-flex h-6 cursor-pointer items-center rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
        >
          Close tab
        </Pressable>
      </div>
    );
  }

  if (!detail || !issue) {
    return (
      <PanelScrollArea>
        <IssueDetailSkeleton />
      </PanelScrollArea>
    );
  }

  const copy = async (text: string, label: string) => {
    if (await copyText(text)) toast.success(`Copied ${label}`);
  };

  const handleDelete = () => {
    deleteIssue.mutate(issue.id, {
      onSuccess: () => {
        setAskedAbout(null);
        toast.success(`Deleted ${issue.code}`);
        onClose();
      },
      onError: (err) => toast.error(err.message || "Couldn't delete issue"),
    });
  };

  const ownerCaptainCard = ownerBotId
    ? captainsQuery.data?.find((c) => c.id === ownerBotId)
    : undefined;
  const issueLink =
    typeof window !== "undefined" && ownerBotId
      ? `${window.location.origin}${captainRoutePath(ownerCaptainCard ?? ownerBotId)}?issue=${encodeURIComponent(issue.code)}`
      : issue.code;

  return (
    <div data-slot="issue-detail-tab" data-issue-code={issue.code} className="flex min-h-0 flex-1 flex-col">
      <PanelScrollArea>
        <div className="flex flex-col gap-4 px-4 pt-3 pb-6">
          {/* Owner · assignee · more */}
          <div className="flex h-7 items-center justify-end gap-1">
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Pressable
                    type="button"
                    aria-label="Owning captain"
                    title="Owning captain"
                    className="inline-flex h-7 max-w-[12rem] cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card pr-1.5 pl-1 text-caption font-medium text-foreground/90 transition-colors hover:border-border-3 hover:text-foreground"
                  />
                }
              >
                {ownerBot ? (
                  <BotAvatar bot={ownerBot} size={18} />
                ) : (
                  <span className="size-[18px] rounded-[5px] bg-secondary" />
                )}
                <span className="truncate">{ownerBot?.name ?? "No captain"}</span>
                <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-52 flat-overlay [&_svg]:stroke-[1.75]">
                <DropdownMenuLabel className="text-micro">Owning captain</DropdownMenuLabel>
                {bots.length === 0 && ownerBot && (
                  <DropdownMenuItem className="text-caption">
                    <BotAvatar bot={ownerBot} size={14} />
                    <span className="truncate">{ownerBot.name}</span>
                    <Check className="ml-auto size-3 text-muted-foreground-2" />
                  </DropdownMenuItem>
                )}
                {bots.map((b) => (
                  <DropdownMenuItem
                    key={b.id}
                    className="text-caption"
                    onClick={() => {
                      if (b.id !== ownerBotId) {
                        patch({ captainId: b.id, assignedThreadId: null }, `Moved ${issue.code} to ${b.name}`);
                      }
                    }}
                  >
                    <BotAvatar bot={b} size={14} />
                    <span className="truncate">{b.name}</span>
                    {b.id === ownerBotId && <Check className="ml-auto size-3 text-muted-foreground-2" />}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>

            <AssigneePicker
              value={issue.assignedThreadId ?? null}
              bot={ownerBot}
              crew={crew}
              crewLoading={crewQuery.isLoading}
              onSelect={(id) => patch({ assignedThreadId: id })}
              ariaLabel="Assignee"
              align="end"
              triggerClassName="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
            >
              <Users className="size-4" />
            </AssigneePicker>

            <DropdownMenu>
              <DropdownMenuTrigger
                render={<PanelIconButton aria-label="More actions" title="More" className="size-7" />}
              >
                <MoreHorizontal className="size-4" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-52 flat-overlay [&_svg]:stroke-[1.75]">
                <DropdownMenuItem className="text-caption" onClick={() => void copy(issueLink, "link")}>
                  <Link2 className="size-3.5" />
                  Copy link
                </DropdownMenuItem>
                <DropdownMenuItem className="text-caption" onClick={() => void copy(issue.code, issue.code)}>
                  <Copy className="size-3.5" />
                  Copy code
                </DropdownMenuItem>
                {issue.githubIssueUrl && (
                  <DropdownMenuItem
                    className="text-caption"
                    onClick={() => void platform.openExternal(issue.githubIssueUrl!)}
                  >
                    <ExternalLink className="size-3.5" />
                    Open on GitHub
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem
                  className="text-caption"
                  disabled={spawningIssueId === issue.id}
                  onClick={() => onSpawnCrew(issue)}
                >
                  <Play className="size-3.5" />
                  {spawningIssueId === issue.id ? "Spawning crew…" : "Spawn crew for this issue"}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  variant="destructive"
                  className="text-caption"
                  disabled={deleteIssue.isPending}
                  onClick={() => setAskedAbout(issue.id)}
                >
                  <Trash2 className="size-3.5" />
                  Delete issue
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>

          {/* Title + meta */}
          <div className="flex flex-col gap-1">
            <TitleEditor issue={issue} />
            <p className="flex items-center gap-1.5 text-caption text-muted-foreground-2">
              <span className="font-mono tabular-nums">{issue.code}</span>
              <span className="text-muted-foreground-3">·</span>
              <span className="tabular-nums">{formatRelativeTimeAgo(issue.createdAt)}</span>
            </p>
          </div>

          <IssueProperties
            issue={issue}
            bot={ownerBot}
            crew={crew}
            crewLoading={crewQuery.isLoading}
            onAddSubIssue={allowCreate ? () => setAddingSub(true) : undefined}
          />

          {issue.activeAsk && issueNeedsYou(issue) && (
            <IssueAskCard
              issue={issue}
              ask={issue.activeAsk}
              canAnswer={detail.canAnswer !== false}
            />
          )}

          <IssueDescription issue={issue} />

          <IssueWorkstreamSection issue={issue} />

          <IssueSubIssues
            issue={issue}
            subIssues={detail.subIssues}
            bot={ownerBot}
            crew={crew}
            adding={allowCreate && addingSub}
            onAddingChange={allowCreate ? setAddingSub : undefined}
            onOpenIssue={onOpenIssue}
          />

          <IssueActivity
            issueId={issue.id}
            detail={detail}
            bot={ownerBot}
            botsById={botsById}
            crew={crew}
          />
        </div>
      </PanelScrollArea>

      <IssueCommentComposer issue={issue} bots={bots} crew={crew} />
      <DeleteIssueQuestion
        issue={issue}
        open={askedAbout === issue.id}
        pending={deleteIssue.isPending}
        onOpenChange={(open) => !open && setAskedAbout(null)}
        onDelete={handleDelete}
      />
    </div>
  );
}
