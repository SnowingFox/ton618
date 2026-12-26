/** A cheap width budget for short table cells and unbroken inline code. A full-width
 * character takes roughly two Latin columns. Stop as soon as the text needs to wrap. */
export function fitsTextColumns(text: string, limit: number): boolean {
  let columns = 0
  for (const char of text) {
    columns += /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\uFF01-\uFF60]/u.test(char) ? 2 : char.length
    if (columns > limit) return false
  }
  return true
}
