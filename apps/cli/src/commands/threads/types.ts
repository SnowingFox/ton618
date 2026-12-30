import type {
  EffortLevel,
  HarnessId,
  PermissionMode,
  ThreadStatus,
} from '@ton618/core/protocol';
import type { GlobalCliOptions } from '../../runtime';

export type ThreadsListOptions = GlobalCliOptions & {
  status?: ThreadStatus;
  project?: string;
  target?: string;
  captainsOnly?: boolean;
  archived?: boolean;
  query?: string;
  limit?: number;
};

export type ThreadsShowOptions = GlobalCliOptions & {
  tail?: number;
  full?: boolean;
  blocks?: boolean;
};

/** What a message hands over besides its text (create, tell; TON-428). Each may be repeated. */
export type ThreadsShareOptions = {
  attach?: string | string[];
  drive?: string | string[];
  quote?: string | string[];
};

export type ThreadsChatOptions = GlobalCliOptions & {
  from?: string;
  ref?: string;
  before?: number | string;
  limit?: number | string;
  output?: string;
};

export type ThreadsCreateOptions = GlobalCliOptions & ThreadsShareOptions & {
  title?: string;
  message?: string;
  crew?: boolean;
  project?: string | number;
  target?: string | number;
  machine?: string | number;
  cwd?: string;
  branch?: string | number;
  base?: string | number;
  worktree?: boolean;
  sandbox?: string | number;
  issue?: string | number;
  /** Flow code (FL-n) whose step the new crew thread takes (create, with --step). */
  flow?: string | number;
  step?: string;
  /** Outcome (OC-n) this crew works for when it is not on the plan flow (create). */
  outcome?: string | number;
  harness?: HarnessId;
  model?: string;
  route?: string;
  effort?: EffortLevel;
  fast?: boolean;
  planMode?: boolean;
  permission?: PermissionMode;
};

export type ThreadsControlOptions = GlobalCliOptions & ThreadsShareOptions & {
  title?: string;
  message?: string;
  /** tell: an issue already assigned to the receiving crew. */
  issue?: string | number;
  /** tell: the crew's whole job for its captain is finished (TON-357). */
  done?: boolean;
  /** tell: false with --no-reply, a one-way message that never starts a turn (TON-471). */
  reply?: boolean;
  /** tell: urgent, an idle captain gets it at once. */
  now?: boolean;
  harness?: HarnessId;
  model?: string;
  route?: string;
  effort?: EffortLevel;
  fast?: boolean;
  planMode?: boolean;
  permission?: PermissionMode;
  pin?: boolean;
  archive?: boolean;
  yes?: boolean;
  deleteSandbox?: boolean;
  saveSandbox?: boolean;
};

export type ThreadsInteractOptions = GlobalCliOptions & {
  answer?: string | string[];
  answersJson?: string;
  skip?: boolean;
  feedback?: string;
  markdown?: string;
  permission?: PermissionMode;
};

export type ThreadsWatchOptions = GlobalCliOptions & {
  interval?: number;
  waitTimeout?: number;
};

export type ThreadsGitOptions = GlobalCliOptions & {
  thread?: string;
};

export type ThreadsRelatedOptions = GlobalCliOptions & {
  thread?: string;
  limit?: number | string;
};

export type ThreadsReactOptions = GlobalCliOptions & {
  thread?: string;
  turn?: string;
  messageKey?: string;
  toggle?: boolean;
  clear?: boolean;
};

export type ThreadsCommandOptions = ThreadsListOptions &
  ThreadsGitOptions &
  ThreadsRelatedOptions &
  ThreadsReactOptions &
  ThreadsShowOptions &
  ThreadsCreateOptions &
  ThreadsControlOptions &
  ThreadsInteractOptions &
  ThreadsWatchOptions;
