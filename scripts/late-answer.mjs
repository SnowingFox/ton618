// Gives the answer to a deletion, or to another request, in the moment when the address is already the next page's and that page is not drawn yet
// (TON-538). On a slow computer this moment is long; here it is hit every time, at any speed.
import { expect } from "bun:test";

/** Goes in front of the script of the page: the answer to a DELETE, or to `method`, waits there once `lateAnswer.until` is set. */
export const LATE_ANSWER = `{
  const late = window.lateAnswer = { until: null, method: "DELETE", held: 0, given: 0, drawn: null, addresses: [] };
  const waiting = [], send = window.fetch.bind(window);
  window.fetch = async (url, init) => {
    const response = await send(url, init);
    if (init?.method !== late.method || late.until === null) return response;
    const text = await response.text(); // read before the wait, so nothing but the page's own code runs after it
    late.held++;
    await new Promise((give) => waiting.push(give));
    return { ok: response.ok, status: response.status, headers: response.headers, text: async () => text };
  };
  for (const name of ["pushState", "replaceState"]) {
    const change = history[name].bind(history);
    history[name] = (...args) => {
      change(...args);
      late.addresses.push(location.pathname);
      if (location.pathname !== late.until) return;
      late.drawn = document.querySelector("main")?.innerText ?? "";
      for (const give of waiting.splice(0)) { late.given++; give(); }
    };
  }
}
`;

/** From here on, the answer to a deletion, or to a request with `method`, comes when the address becomes `path`. */
export const answerAt = (page, path, method = "DELETE") => page.evaluate(([until, method]) => { Object.assign(window.lateAnswer, { until, method, addresses: [] }); }, [path, method]);
/** The server has answered, and the page doesn't know it yet. */
export const answerHeld = (page) => page.waitForFunction(() => window.lateAnswer.held === 1);

/** The answer came in that moment, while `left` was still drawn, and the address never became another one than `path`. */
export async function expectStayed(page, path, left) {
  const late = await page.evaluate(() => window.lateAnswer);
  expect(late.given).toBe(1);
  expect(late.drawn).toContain(left);
  expect(late.addresses).toEqual([path]);
  expect(new URL(page.url()).pathname).toBe(path);
}
