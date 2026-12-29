import { DriveOverviewCard } from "./drive-overview-card";
import { registerWorkstreamDriveCard } from "../workstreams";

// Wire Captain Drive into Workstream Overview's header slot (TON-222 + TON-228).
registerWorkstreamDriveCard(DriveOverviewCard);

export { DriveOverviewCard, type DriveOverviewCardProps } from "./drive-overview-card";
export { CaptainDriveTab, type CaptainDriveTabProps } from "./captain-drive-tab";
export { DriveFilePreviewPane } from "./drive-file-preview";
export {
  DRIVE_QUOTA_BAR_THRESHOLD,
  MAX_DRIVE_TEXT_PREVIEW_BYTES,
  classifyDriveEntry,
  driveCodeLanguage,
  driveFileExt,
  driveMarkdownSnippet,
  driveParentPath,
  driveQuotaRatio,
  formatDriveBytes,
  formatDriveFooterSummary,
  partitionOverviewDrive,
  shouldShowDriveQuotaBar,
  type DriveFileCategory,
} from "./drive-model";
