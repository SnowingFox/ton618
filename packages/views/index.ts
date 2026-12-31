export {
  NavigationProvider,
  useNavigation,
  useOptionalNavigation,
  AppLink,
  CAPTAINS_STATIC_SEGMENTS,
  botIdFromPathname,
  captainRoutePath,
  isPathnameForThread,
  threadRoutePath,
  workstreamRoutePath,
  type NavigationAdapter,
  type NavigationProviderProps,
  type AppLinkProps,
  type ThreadRouteTarget,
} from "./navigation";
export { usePathnameNow } from "./navigation/router-address";
export { WebNavigationProvider } from "./navigation/web";
export { Ton618WebApp, type Ton618WebAppProps } from "./web-app";

export {
  Ton618Shell,
  MainSidebar,
  TopBar,
  TopBarTrailing,
  CommandPalette,
  type Ton618ShellProps,
  type MainSidebarProps,
  type TopBarProps,
  AppErrorBoundary,
  CalmErrorFallback,
  RouteErrorBoundary,
  SectionErrorBoundary,
  SilentErrorBoundary,
  type RouteErrorBoundaryProps,
} from "./shell/app-shell";

export { Ton618Routes } from "./routes";

export { HomePage } from "./home/home-page";
export { IssuesPage } from "./issues/issues-page";
export { ThreadPage } from "./thread/thread-page";
export { ThreadsListPage } from "./threads/threads-page";
export { ProjectsPage } from "./projects/projects-page";
export { ProjectDetailPage } from "./projects/project-detail-page";
export { ProjectHoverCard } from "./projects/project-hover-card";
export { ProjectMonogram } from "./projects/project-ui";
export { newProjectPath } from "./projects/new-project-model";
export { projectSources, type ProjectSource, type SourceRowState, type SourceStepProps } from "./projects/project-sources";
export { MachinesPage } from "./machines/machines-page";
export { SettingsLayout } from "./settings/settings-layout";
export { settingsPageName } from "./settings/settings-registry";
export { AuthGate, isUnauthorized } from "./settings/auth-gate";
export { DevTool, MockSessionMarker, MockSignInPanel, type DevToolProps } from "./devtool";
export { SignInPage } from "./settings/signin-page";
export { CliAuthPage } from "./settings/cli-auth-page";
export { OnboardingPage } from "./onboarding/onboarding-page";
export {
  onboardingModelPanels,
  type OnboardingModelPanel,
  type OnboardingModelPanelProps,
} from "./onboarding/onboarding-model-panels";
export { onboardingSteps, type OnboardingStep, type OnboardingStepProps } from "./onboarding/onboarding-steps";
export { setupItems, type SetupItem, type SetupItemState } from "./setup/setup-items";
export { StepHeader as OnboardingStepHeader } from "./onboarding/bare-route-chrome";
export { ONBOARDING_GROUP_CLASS } from "./onboarding/onboarding-model";
export { InvitationsPage } from "./onboarding/invitations-page";
export { InviteLinkPage } from "./onboarding/invite-link-page";
export { BillingSettings } from "./settings/billing-settings";
export { MembersSettings } from "./settings/members-settings";
export { LarkIntegrationPage } from "./settings/connectors/lark-integration-page";
export { settingsIntegrations, type SettingsIntegration } from "./settings/integrations/settings-integrations";
export {
  FundingSheet,
  useFundingGate,
  type FundingNeed,
} from "./billing/funding-sheet";
export { ComposerCreditsNotice, UsageCreditsNotice } from "./billing/credits-notice";
export { AdminLayout } from "./admin/admin-layout";
export { UpdatesSettings } from "./settings/updates-settings";
export { UpdateNotification } from "./updates/update-notification";
export { AppearanceSync } from "./common/appearance-sync";
export {
  CaptainAvatar,
  CaptainDialogHost,
  CaptainPage,
  CaptainRow,
  FleetPage,
  SidebarCaptainsSection,
  closeCaptainDialog,
  defaultCaptainAvatar,
  openEditCaptainDialog,
  openNewCaptainDialog,
  useCaptainDialogState,
  type CaptainAvatarProps,
} from "./captains";
export {
  NewWorkstreamDialogHost,
  SidebarWorkstreamsSection,
  WorkstreamsPage,
  WorkstreamOverviewHeader,
  openNewWorkstreamDialog,
  registerWorkstreamChatCard,
  registerWorkstreamDriveCard,
  type WorkstreamChatCard,
  type WorkstreamDriveCard,
} from "./workstreams";
export * from "./outcomes";
export {
  DriveOverviewCard,
  CaptainDriveTab,
  type DriveOverviewCardProps,
  type CaptainDriveTabProps,
} from "./drive";
export {
  MemoryOverviewCard,
  CaptainMemoryTab,
  type MemoryOverviewCardProps,
  type CaptainMemoryTabProps,
} from "./memory";
export {
  FloatingJobsIndicator,
  JobProgressBar,
  JobProgressRing,
  SidebarJobsIndicator,
  useVisibleJobs,
} from "./jobs/jobs-indicator";

export { ComposerCard, type ComposerCardProps } from "./composer/composer-card";
export {
  PlanTray,
  ResolvedPlanPill,
  extractPlanOverview,
  type PlanTrayProps,
} from "./thread/plan-tray";
export {
  QuestionTray,
  ResolvedQuestionPill,
  type QuestionTrayProps,
} from "./thread/question-tray";
export { ApprovalTray, type ApprovalTrayProps } from "./thread/approval-tray";
export { ModelPicker, type ModelPickerProps } from "./model-picker/model-picker";
export {
  ModelDetailCard,
  type ModelDetailCardProps,
} from "./model-picker/model-detail-card";
export {
  pickCompatibleModel,
  isModelCompatible,
  isModelSelectable,
  filterCompatibleModels,
  findModelEntry,
} from "./model-picker/model-compat";
export { HarnessMenu, type HarnessMenuProps } from "./composer/harness-menu";
export {
  PermissionMenu,
  PERMISSION_MODE_OPTIONS,
  getPermissionModeLabel,
  type PermissionMenuProps,
} from "./composer/permission-menu";
export {
  ContextUsageButton,
  type ContextUsageButtonProps,
} from "./composer/context-usage-popover";
export { useIsMobile } from "./composer/use-is-mobile";
export {
  WorkspacePanel,
  useWorkspacePanelStore,
  useThreadWorkspacePanelState,
  type WorkspacePanelProps,
  type WorkspacePanelTab,
} from "./workspace-panel";
export {
  ThreadEntityResolverProvider,
  IssueEntityChip,
  ThreadEntityChip,
  PREntityChip,
  type ThreadEntityResolverProviderProps,
} from "./entities";
