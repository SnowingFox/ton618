import type {
  CreateMachineInput,
  DevicePairing,
  MachineCheckpoint,
  MachineDetail,
  MachinesConfig,
  PairedDevice,
  DeviceFacts,
  SSHHostCreated,
  SSHHostInput,
  SSHHostTest,
} from "../protocol/machines";
import type {
  DesktopEnrollInput,
  DesktopEnrollResult,
} from "../protocol/auth";
import type {
  MachineMetricsSeries,
  TelemetryEvent,
} from "../protocol/admin";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export interface ListMachinesParams {
  projectId?: string;
}

export interface UpdateMachineInput {
  name?: string;
  /** Applies on the next boot. */
  size?: string;
}

export interface ApprovePairingInput {
  memberUserIds?: string[];
  name: string;
  access: PairedDevice["access"];
  /** The device the approver confirmed this computer was before (see EarlierDevicePrompt). */
  earlierDevice?: string;
}

export interface UpdateDeviceInput {
  sharingVersion?: number;
  memberUserIds?: string[];
  name?: string;
  access?: PairedDevice["access"];
}

/** `POST /api/devices/setup-keys`: a single-use key for `ton618-daemon pair --key`. */
export interface DeviceSetupKey {
  /** Non-secret key id used to poll `GET /api/devices/setup-keys/{id}` (TON-334). */
  id?: string;
  key: string;
  access: PairedDevice["access"];
  expiresAt: string;
  /** URL devices reach the server at (its public URL, else the request origin). */
  serverUrl: string;
}

/** `GET /api/devices/setup-keys/{id}`: resolution state of a minted setup key (TON-334). */
export interface DeviceSetupKeyStatus {
  id: string;
  status: "pending" | "paired" | "already_paired" | "expired" | "failed";
  nodeId?: string;
  alreadyPaired?: boolean;
  device?: PairedDevice;
  expiresAt: string;
}

/** Range for machine metric series. */
export type MachineMetricsRange = "1h" | "24h";

/** `POST /api/devices/pairings/{id}/approve` response. */
export interface ApprovedPairing {
  pairing: DevicePairing;
  device: PairedDevice;
}

export const machineClientMethods = {
  // Cloud machines
  getMachinesConfig(this: Ton618ApiTransport, signal?: AbortSignal): Promise<MachinesConfig> {
    return this.request<MachinesConfig>("/api/machines/config", { signal });
  },

  async listMachines(
    this: Ton618ApiTransport,
    params?: ListMachinesParams,
    signal?: AbortSignal,
  ): Promise<MachineDetail[]> {
    const data = await this.request<unknown>("/api/machines", {
      query: { projectId: params?.projectId },
      signal,
    });
    return asArray<MachineDetail>(data);
  },

  createMachine(this: Ton618ApiTransport, input: CreateMachineInput): Promise<MachineDetail> {
    return this.request<MachineDetail>("/api/machines", {
      method: "POST",
      body: input,
    });
  },

  getMachine(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}`, { signal });
  },

  updateMachine(this: Ton618ApiTransport, id: string, patch: UpdateMachineInput): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  deleteMachine(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/machines/${enc(id)}`, {
      method: "DELETE",
    });
  },

  wakeMachine(this: Ton618ApiTransport, id: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/wake`, {
      method: "POST",
    });
  },

  sleepMachine(this: Ton618ApiTransport, id: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/sleep`, {
      method: "POST",
    });
  },

  /** Hold the machine awake for `hours` (1..4, server default 4). */
  keepMachineAwake(this: Ton618ApiTransport, id: string, hours?: number): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/keep-awake`, {
      method: "POST",
      body: hours === undefined ? {} : { hours },
    });
  },

  cancelKeepAwake(this: Ton618ApiTransport, id: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/keep-awake`, {
      method: "DELETE",
    });
  },

  checkpointMachine(this: Ton618ApiTransport, id: string): Promise<MachineCheckpoint> {
    return this.request<MachineCheckpoint>(
      `/api/machines/${enc(id)}/checkpoint`,
      { method: "POST" },
    );
  },

  restoreMachine(this: Ton618ApiTransport, id: string, checkpointId: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/restore`, {
      method: "POST",
      body: { checkpointId },
    });
  },

  async listMachineEvents(
    this: Ton618ApiTransport,
    id: string,
    limit?: number,
    signal?: AbortSignal,
  ): Promise<TelemetryEvent[]> {
    const data = await this.request<unknown>(
      `/api/machines/${enc(id)}/events`,
      { query: { limit }, signal },
    );
    return asArray<TelemetryEvent>(data);
  },

  getMachineMetrics(
    this: Ton618ApiTransport,
    id: string,
    range?: string,
    signal?: AbortSignal,
  ): Promise<MachineMetricsSeries> {
    return this.request<MachineMetricsSeries>(
      `/api/machines/${enc(id)}/metrics`,
      { query: { range }, signal },
    );
  },

  // Paired devices (always-on devboxes running ton618-daemon)
  async listDevices(this: Ton618ApiTransport, signal?: AbortSignal): Promise<PairedDevice[]> {
    const data = await this.request<unknown>("/api/devices", { signal });
    return asArray<PairedDevice>(data);
  },

  /** A device's agent CLIs and whether Magpie answers there (TON-196). */
  getDeviceFacts(this: Ton618ApiTransport, nodeId: string, signal?: AbortSignal): Promise<DeviceFacts> {
    return this.request<DeviceFacts>(`/api/devices/${enc(nodeId)}/facts`, { signal });
  },

  /** Mint a single-use setup key: `pair --key` then connects with this scope, no approval step. */
  createDeviceSetupKey(this: Ton618ApiTransport, access: PairedDevice["access"], memberUserIds?: string[]): Promise<DeviceSetupKey> {
    return this.request<DeviceSetupKey>("/api/devices/setup-keys", {
      method: "POST",
      body: { access, memberUserIds },
    });
  },

  /** Check whether a minted setup key resolved to a new or already-registered device (TON-334). */
  getDeviceSetupKeyStatus(
    this: Ton618ApiTransport,
    id: string,
    signal?: AbortSignal,
  ): Promise<DeviceSetupKeyStatus> {
    return this.request<DeviceSetupKeyStatus>(`/api/devices/setup-keys/${enc(id)}`, { signal });
  },

  async listDevicePairings(this: Ton618ApiTransport, signal?: AbortSignal): Promise<DevicePairing[]> {
    const data = await this.request<unknown>("/api/devices/pairings", {
      signal,
    });
    return asArray<DevicePairing>(data);
  },

  /** Approve a pending pairing; the server returns the decided pairing and the new device. */
  approvePairing(this: Ton618ApiTransport, id: string, input: ApprovePairingInput): Promise<ApprovedPairing> {
    return this.request<ApprovedPairing>(
      `/api/devices/pairings/${enc(id)}/approve`,
      { method: "POST", body: input },
    );
  },

  rejectPairing(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/devices/pairings/${enc(id)}/reject`, {
      method: "POST",
    });
  },

  updateDevice(this: Ton618ApiTransport, nodeId: string, patch: UpdateDeviceInput): Promise<PairedDevice> {
    return this.request<PairedDevice>(`/api/devices/${enc(nodeId)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  /**
   * Test an SSH host (TON-160): connects once with the key and reports the host key to
   * confirm. A failure is `ok: false` with a short reason; nothing is stored.
   */
  testSshHost(this: Ton618ApiTransport, input: SSHHostInput): Promise<SSHHostTest> {
    return this.request<SSHHostTest>("/api/devices/ssh/test", {
      method: "POST",
      body: input,
    });
  },

  /** Add an SSH host with its key and the host key the person confirmed. */
  createSshHost(this: Ton618ApiTransport, input: SSHHostInput): Promise<SSHHostCreated> {
    return this.request<SSHHostCreated>("/api/devices/ssh", {
      method: "POST",
      body: input,
    });
  },

  /**
   * Add or replace an SSH host's key. Without `hostKey` (a host with none pinned) the server
   * answers 422 with the host key to confirm.
   */
  setSshHostKey(
    this: Ton618ApiTransport,
    nodeId: string,
    input: { privateKey: string; passphrase?: string; hostKey?: string },
  ): Promise<SSHHostCreated> {
    return this.request<SSHHostCreated>(`/api/devices/${enc(nodeId)}/ssh-key`, {
      method: "PUT",
      body: input,
    });
  },

  /**
   * Ask a connected device to check for a new ton618-daemon now and install it (TON-198); it
   * restarts on it once no agent is running. Owner or admin only.
   */
  updateDeviceDaemon(this: Ton618ApiTransport, nodeId: string): Promise<PairedDevice> {
    return this.request<PairedDevice>(`/api/devices/${enc(nodeId)}/update`, {
      method: "POST",
    });
  },

  /** Revoke the device's token and disconnect it (an SSH host is removed). */
  revokeDevice(this: Ton618ApiTransport, nodeId: string): Promise<void> {
    return this.request<void>(`/api/devices/${enc(nodeId)}`, {
      method: "DELETE",
    });
  },

  /** Auto-enroll the signed-in user's Desktop app as a personal device node. */
  enrollDesktopDevice(this: Ton618ApiTransport, input: DesktopEnrollInput): Promise<DesktopEnrollResult> {
    return this.request<DesktopEnrollResult>("/api/devices/enroll", {
      method: "POST",
      body: input,
    });
  },
};

export type MachineClientMethods = StripThis<typeof machineClientMethods>;
