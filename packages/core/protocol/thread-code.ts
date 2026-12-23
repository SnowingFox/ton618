/** A thread's short code as the server reads one: TH-12, in any case. A thread id never looks like this. */
export function isThreadCode(value: string): boolean {
  return /^th-[0-9]+$/i.test(value);
}
