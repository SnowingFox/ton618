import { DriveOverviewCard } from "./drive-overview-card";
import { registerWorkstreamDriveCard } from "../workstreams";

// Wire Captain Drive into Workstream Overview's header slot (TON-222 + TON-228).
registerWorkstreamDriveCard(DriveOverviewCard);

export { DriveOverviewCard, type DriveOverviewCardProps } from "./drive-overview-card";
export { CaptainDriveTab, type CaptainDriveTabProps } from "./captain-drive-tab";
export {
  DRIVE_QUOTA_BAR_THRESHOLD,
  MAX_DRIVE_TEXT_PREVIEW_BYTES,
  buildDriveBreadcrumbs,
  classifyDriveEntry,
  driveCodeLanguage,
  driveExtensionBadge,
  driveFileExt,
  driveMarkdownSnippet,
  driveParentPath,
  driveQuotaRatio,
  formatDriveBytes,
  formatDriveFolderCount,
  formatDriveFooterSummary,
  partitionDriveEntries,
  partitionOverviewDrive,
  shouldShowDriveQuotaBar,
  type DriveBreadcrumb,
  type DriveFileCategory,
} from "./drive-model";
