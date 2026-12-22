import type { EarlierDevicePrompt } from '@ton618/core/protocol';
import { canPrompt } from '../cli/ai-mode';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';

type Client = ReturnType<TonCommandRuntime['createClient']>;
type ApproveInput = Parameters<Client['approvePairing']>[1];

const earlierDevicePrompt = (error: unknown): EarlierDevicePrompt | null => {
  const { code, details } = error as { code?: string; details?: Partial<EarlierDevicePrompt> };
  if (code !== 'confirm_earlier_device' || !details?.earlierDevice?.nodeId) return null;
  return { earlierDevice: details.earlierDevice, hostname: details.hostname ?? '' };
};

/** What approving gives the computer, with both host names when they differ (TON-367). */
export const earlierDeviceText = ({ earlierDevice: d, hostname }: EarlierDevicePrompt): string => {
  const text = `This is ${d.name}, paired before; it keeps its projects, folders and threads.`;
  if (hostname.toLowerCase() === d.hostname.toLowerCase()) return text;
  return `${text} It was ${d.hostname} then and is ${hostname} now. If that is another computer, don't approve it: the device would move there and the earlier computer would be disconnected.`;
};

/** Approves a pairing; one that gives a computer its earlier device back is confirmed first. */
export const approveDevicePairing = async (
  runtime: TonCommandRuntime,
  options: GlobalCliOptions & { yes?: boolean; y?: boolean },
  client: Client,
  id: string,
  input: ApproveInput
) => {
  try {
    return await client.approvePairing(id, input);
  } catch (error) {
    const prompt = earlierDevicePrompt(error);
    if (!prompt) throw error;
    const text = earlierDeviceText(prompt);
    if (options.yes !== true && options.y !== true) {
      if (!canPrompt(options, runtime)) throw new SilentError(`${text} Not approved. Run it again with --yes to confirm.`);
      if (!(await runtime.confirm(`${text} Approve it?`))) throw new SilentError('Cancelled.');
    }
    return client.approvePairing(id, { ...input, earlierDevice: prompt.earlierDevice.nodeId });
  }
};
