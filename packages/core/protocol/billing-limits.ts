import type { BillingPlan } from "./billing";

/**
 * Why new work waits (TON-621). Only work that ton618 bills waits: Cloud sandboxes and Official models. A
 * person's own agent, key and computer never do. A turn that already runs goes on to its end.
 */
export interface WorkPause {
  code: "out_of_credits" | "member_cap" | "organization_cap";
  /** One plain sentence for the person. */
  message: string;
  /** RFC 3339: when it goes on without anybody doing something (a new month). Absent: only after a top-up. */
  resetsAt?: string;
  /** Who can add credits or raise the cap: the workspace's owners and admins, at most five. */
  raisedBy?: { userId: string; name: string }[];
}

/** Used of a limit. limit 0: there is none. */
export interface LimitUse {
  used: number;
  limit: number;
}

/** GET /api/billing/limits: what the workspace's plan allows, and what is in use now. */
export interface PlanLimits {
  /** False on a server that doesn't bill: no plan limit applies there and every limit is 0. */
  enforced: boolean;
  planId: BillingPlan["id"];
  /** Memory of the sandboxes that run or start now, in MB. Not those on the workspace's own service. */
  memoryMb: LimitUse;
  /** The largest sandbox. 0 and 0: any size. */
  largestSize: { vcpu: number; memoryGb: number };
  driveBytes: LimitUse;
  /** Shown only: nothing is refused or charged above it yet. */
  snapshotBytes: LimitUse;
  /** Turns that wait for memory now. */
  waiting: number;
  /** Shortest time between two runs of an automation. */
  automationMinutes: number;
  /** Set while new work of the reader waits for credits or a cap. */
  pause?: WorkPause;
  /** A provider doesn't say how large a snapshot is, so snapshotBytes.used is too low. */
  snapshotSizeUnknown?: boolean;
  /** This server has no limits, and the workspace has used nothing: there is nothing to show. */
  nothing?: boolean;
}

/** What somebody may spend in a calendar month (UTC), in micro-USD. capMicros null: no cap. */
export interface SpendCap {
  capMicros: number | null;
  /** Credits and balance spent this month. Included machine minutes and free use don't count. */
  spentMicros: number;
}

export interface MemberCap extends SpendCap {
  userId: string;
  name: string;
  avatarUrl?: string;
  /** True: this person has a cap of their own (or none, with capMicros null). False: the default applies. */
  own: boolean;
}

/** GET /api/billing/caps. Members read the organization and themselves, owners and admins everybody. */
export interface BillingCaps {
  /** False on a server that doesn't bill: caps can't be set there and nothing is checked. */
  enforced: boolean;
  /** The first day of the month, and when the next one begins (RFC 3339). */
  month: string;
  resetsAt: string;
  organization: SpendCap;
  /** For every person without a cap of their own. null: no cap. */
  memberDefaultMicros: number | null;
  members: MemberCap[];
  canEdit: boolean;
}

/** PATCH /api/billing/caps (owners and admins, in the app). A field that is left out stays. null: no cap. */
export interface UpdateBillingCapsInput {
  organizationMicros?: number | null;
  memberDefaultMicros?: number | null;
}

/**
 * PUT /api/billing/caps/members/{userId}: a cap of this person's own, null for none.
 * DELETE on the same path goes back to the default. Both answer with BillingCaps.
 */
export interface SetMemberCapInput {
  capMicros: number | null;
}

/** POST /api/billing/contact: a signed-in person asks about Enterprise. 201 with the request, 429 after three a day. */
export interface EnterpriseContactInput {
  company: string;
  /** How many people, as the form offers it: "1-10", "11-50", "51-200", "201-1000", "1000+". */
  size: string;
  message: string;
}

/** GET /api/admin/enterprise-requests (server operator): newest first. */
export interface EnterpriseRequest extends EnterpriseContactInput {
  id: string;
  createdAt: string;
  workspaceId: string;
  workspaceName: string;
  userId: string;
  userName: string;
  userEmail: string;
}
