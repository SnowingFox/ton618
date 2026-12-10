import type { EffortLevel, HarnessId, PermissionMode } from '@ton618/core/protocol';
import type { GlobalCliOptions } from '../../runtime';

export type CaptainsCommandOptions = GlobalCliOptions & {
  name?: string;
  description?: string;
  soulFile?: string;
  project?: string;
  target?: string;
  cwd?: string;
  branch?: string;
  harness?: HarnessId;
  model?: string;
  route?: string;
  effort?: EffortLevel;
  fast?: boolean;
  permission?: PermissionMode;
  message?: string;
  pin?: boolean;
  archive?: boolean;
  archived?: boolean;
};
