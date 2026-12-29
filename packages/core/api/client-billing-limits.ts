import type {
  BillingCaps,
  EnterpriseContactInput,
  EnterpriseRequest,
  PlanLimits,
  SetMemberCapInput,
  UpdateBillingCapsInput,
} from "../protocol/billing-limits";
import { type StripThis, type Ton618ApiTransport, asArray, enc } from "./client-transport";

/** Plan limits, spending caps and the Enterprise contact (TON-621). */
export const billingLimitsClientMethods = {
  getPlanLimits(this: Ton618ApiTransport, signal?: AbortSignal): Promise<PlanLimits> {
    return this.request<PlanLimits>("/api/billing/limits", { signal });
  },

  getBillingCaps(this: Ton618ApiTransport, signal?: AbortSignal): Promise<BillingCaps> {
    return this.request<BillingCaps>("/api/billing/caps", { signal });
  },

  updateBillingCaps(this: Ton618ApiTransport, input: UpdateBillingCapsInput): Promise<BillingCaps> {
    return this.request<BillingCaps>("/api/billing/caps", { method: "PATCH", body: input });
  },

  /** A cap of this person's own, null for none. */
  setMemberCap(this: Ton618ApiTransport, userId: string, input: SetMemberCapInput): Promise<BillingCaps> {
    return this.request<BillingCaps>(`/api/billing/caps/members/${enc(userId)}`, { method: "PUT", body: input });
  },

  /** Back to the default. */
  clearMemberCap(this: Ton618ApiTransport, userId: string): Promise<BillingCaps> {
    return this.request<BillingCaps>(`/api/billing/caps/members/${enc(userId)}`, { method: "DELETE" });
  },

  contactEnterprise(this: Ton618ApiTransport, input: EnterpriseContactInput): Promise<EnterpriseRequest> {
    return this.request<EnterpriseRequest>("/api/billing/contact", { method: "POST", body: input });
  },

  /** Server operator only. */
  async listEnterpriseRequests(this: Ton618ApiTransport, signal?: AbortSignal): Promise<EnterpriseRequest[]> {
    return asArray<EnterpriseRequest>(await this.request<unknown>("/api/admin/enterprise-requests", { signal }));
  },
};

export type BillingLimitsClientMethods = StripThis<typeof billingLimitsClientMethods>;
