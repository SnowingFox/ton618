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

export type ThreadsCreateOptions = GlobalCliOptions & {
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

export type ThreadsControlOptions = GlobalCliOptions & {
  title?: string;
  message?: string;
  /** tell: the crew's whole job for its captain is finished (TON-357). */
  done?: boolean;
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
