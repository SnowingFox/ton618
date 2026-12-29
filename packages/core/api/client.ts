import type { BotMemory } from "../protocol/fleet";
import { createCaptainMemoryApi } from "./memory";
import { createGitHostsApi } from "./git-hosts";
import { createTurnHoldApi } from "./turn-hold";
import { createSandboxPreviewsApi } from "./previews";
import { Ton618ApiError, Ton618ApiTransport } from "./client-transport";
import { authWorkspaceClientMethods, type AuthWorkspaceClientMethods } from "./client-auth-workspaces";
import { billingLimitsClientMethods, type BillingLimitsClientMethods } from "./client-billing-limits";
import { billingAdminClientMethods, type BillingAdminClientMethods } from "./client-billing-admin";
import { captainClientMethods, type CaptainClientMethods } from "./client-captains";
import { cloudClientMethods, type CloudClientMethods } from "./client-cloud";
import { connectorClientMethods, type ConnectorClientMethods } from "./client-connectors";
import { driveClientMethods, type DriveClientMethods } from "./client-drive";
import { machineClientMethods, type MachineClientMethods } from "./client-machines";
import { projectClientMethods, type ProjectClientMethods } from "./client-projects";
import { providerClientMethods, type ProviderClientMethods } from "./client-providers";
import { targetClientMethods, type TargetClientMethods } from "./client-targets";
import { threadClientMethods, type ThreadClientMethods } from "./client-threads";
import { turnClientMethods, type TurnClientMethods } from "./client-turns";
import { workflowClientMethods, type WorkflowClientMethods } from "./client-workflows";

export {
  Ton618ApiError,
  blobIdFromAttachmentUrl,
  isInlineAttachmentData,
  isMissingEndpointError,
  parseRetryAfterSeconds,
  toWireAttachments,
  type Ton618ApiClientOptions,
} from "./client-transport";

export type {
  CreateProviderInput,
  DisconnectProviderResult,
  HealthResponse,
  ProbeProviderInput,
  ProbeProviderResult,
  ReconnectProviderResult,
  RefreshProviderResult,
  UpdateCheckResponse,
  UpdateProviderInput,
} from "./client-providers";

export type {
  CreateBranchInput,
  CreateTargetInput,
  CreateWorktreeInput,
  DeleteBranchInput,
  RemoveWorktreeInput,
  SetThreadWorktreeInput,
  UpdateTargetInput,
} from "./client-targets";

export { SERVER_TOO_OLD } from "./client-projects";
export type {
  AddProjectFoldersInput,
  AddProjectLocationInput,
  CreateProjectInput,
  ProjectGitUrlProbeHostKind,
  ProjectGitUrlProbeResult,
  ProjectGitUrlProbeStatus,
  StartPrebuildInput,
  UpdateProjectInput,
} from "./client-projects";

export type {
  CreateSideThreadInput,
  CreateThreadInput,
  GetThreadHistoryParams,
  GetThreadOptions,
  ListThreadsParams,
  UpdateThreadInput,
  UploadAttachmentOptions,
  UploadedAttachmentResponse,
} from "./client-threads";

export {
  isQueuedSendResponse,
  isSteeredTurnResponse,
  type AnswerQuestionInput,
  type DecidePlanInput,
  type EditTurnInput,
  type RetryTurnInput,
  type SendTurnInput,
  type SendTurnResult,
  type SteeredTurnResponse,
  type TellThreadInput,
  type TurnReaction,
  type TurnReactionsResponse,
} from "./client-turns";

export type {
  ApprovePairingInput,
  ApprovedPairing,
  DeviceSetupKey,
  DeviceSetupKeyStatus,
  ListMachinesParams,
  MachineMetricsRange,
  UpdateDeviceInput,
  UpdateMachineInput,
} from "./client-machines";

export type {
  ApproveCliAuthInput,
  ChangePasswordInput,
  CreateWorkspaceInput,
  CreateWorkspaceInvitationInput,
  CreateWorkspaceInviteLinkInput,
  PasswordLoginInput,
  UpdateWorkspaceInput,
  VerifyEmailOtpInput,
} from "./client-auth-workspaces";

export type { ImportGitHubIssuesInput, IssueCommentAuthor } from "./client-workflows";

export type {
  AdminEventsQuery,
  AdminRange,
  AdminRunsQuery,
  AdminStorageStatus,
  AdminUsageOverviewQuery,
  AuditLogQuery,
  BillingUsageParams,
  BillingUsageQuery,
  CheckGrantInput,
  CheckGrantResult,
  CheckoutCreditsInput,
  CheckoutPlanInput,
  CreateMcpServerInput,
  CursorPageQuery,
  GatewayRequestsQuery,
  GrantCheckResult,
  ImportMCPServersInput,
  ImportWorkspaceSkillsInput,
  ListAdminEventsParams,
  ListAdminRunsParams,
  ListAuditLogParams,
  ListGatewayRequestsParams,
  ListLedgerParams,
  StorageHealthSummary,
  UpdateWorkspaceSkillInput,
  UsageSummaryQuery,
} from "./client-billing-admin";

export class Ton618ApiClient extends Ton618ApiTransport {
  readonly memory = createCaptainMemoryApi((path, options) => this.request(path, options));
  readonly gitHosts = createGitHostsApi((path, options) => this.request(path, options));
  readonly turnHold = createTurnHoldApi((path, options) => this.request(path, options));
  readonly previews = createSandboxPreviewsApi(
    (path, options) => this.request(path, options),
    {
      buildUrl: (p) => this.buildUrl(p),
      fetch: (i, init) => this.fetchImpl(i, init),
      getDefaultHeaders: () => this.defaultHeaders,
      getAuthToken: () => this.getAuthToken?.(),
      createError: (m, o) => new Ton618ApiError(m, o),
    },
  );

  getBotMemory(id: string, signal?: AbortSignal): Promise<BotMemory> {
    return this.memory.getLegacy(id, signal);
  }

  addBotMemory(
    id: string,
    fact: string,
    options: { date?: string; by?: string } = {},
  ): Promise<BotMemory> {
    return this.memory.addLegacy(id, fact, options);
  }
}

export interface Ton618ApiClient
  extends ProviderClientMethods,
    TargetClientMethods,
    ProjectClientMethods,
    ThreadClientMethods,
    TurnClientMethods,
    MachineClientMethods,
    AuthWorkspaceClientMethods,
    CaptainClientMethods,
    WorkflowClientMethods,
    CloudClientMethods,
    DriveClientMethods,
    BillingAdminClientMethods,
    BillingLimitsClientMethods,
    ConnectorClientMethods {}

Object.assign(
  Ton618ApiClient.prototype,
  providerClientMethods,
  targetClientMethods,
  projectClientMethods,
  threadClientMethods,
  turnClientMethods,
  machineClientMethods,
  authWorkspaceClientMethods,
  captainClientMethods,
  workflowClientMethods,
  cloudClientMethods,
  driveClientMethods,
  billingAdminClientMethods,
  billingLimitsClientMethods,
  connectorClientMethods,
);
