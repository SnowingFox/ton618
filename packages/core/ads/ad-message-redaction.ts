/**
 * What of a person's message may leave for the ad network.
 *
 * ton618 messages are work: they carry code, paths, hosts and sometimes credentials. An ad only
 * needs the topic, so everything that could identify a system or open one is cut before the
 * request. This is best effort (a password written as prose has no shape to match), which is why
 * only the person's own latest message is ever considered: no answers, tool output or files.
 */

/** Longest topic text sent. */
export const AD_MESSAGE_MAX_CHARS = 500;
/** Less than this left after the cuts says nothing about the topic: no request is made. */
const MIN_TOPIC_CHARS = 12;

const CUTS: readonly RegExp[] = [
  // Code blocks and key files, closed or not
  /```[\s\S]*?(?:```|$)/g,
  /-----BEGIN [\s\S]*?(?:-----END [^-]+-----|$)/g,
  // Links (they name internal systems and can carry credentials), then emails and user@host
  /\b[a-z][a-z0-9+.-]*:\/\/\S+/gi,
  /[\w.+-]+@[\w-]+(?:\.[\w-]+)*/g,
  // name=value and name: value for anything that sounds like a credential
  /[\w-]*(?:api[_-]?key|token|secret|passw(?:or)?d|pwd|credential)[\w-]*\s*[:=]\s*\S+/gi,
  /\bbearer\s+\S+/gi,
  // Host names with two or more dots, IP addresses, file paths
  /\b[\w-]+(?:\.[\w-]+){2,}(?::\d+)?\b/g,
  /(?:~|\.{1,2})?(?:\/[\w.@-]+){2,}\/?/g,
  // Long opaque strings: keys, hashes, ids
  /(?=[\w+/=-]*\d)[\w+/=-]{20,}/g,
];

/** The topic of `message` for an ad request, or null when nothing useful is left. */
export function adTopicFromMessage(message: string): string | null {
  let text = message;
  for (const cut of CUTS) text = text.replace(cut, " ");
  text = text.replace(/\s+/g, " ").trim().slice(0, AD_MESSAGE_MAX_CHARS).trim();
  return text.length >= MIN_TOPIC_CHARS ? text : null;
}
