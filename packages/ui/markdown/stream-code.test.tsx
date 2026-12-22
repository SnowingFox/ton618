import { describe, expect, test } from "bun:test";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";
import { remarkOpenEnd } from "./remark-open-end";
import { HOLD_MS, StreamPlan } from "./stream-plan";
import type { MdastNode } from "./stream-parts";

/*
 * TON-389: code is literal. At every length of a streamed message, every code block that is drawn (and
 * that Copy takes its text from) is exactly what the parser finds in the plain text up to there.
 * FUZZ_CASES=5000 runs more random documents.
 */

const LIVE = { streaming: true, paced: true, selected: false };
const parser = unified().use(remarkParse).use(remarkGfm, { singleTilde: false }).freeze();

function codeIn(tree: MdastNode): string[] {
  if (tree.type === "code") return [tree.value!];
  return (tree.children ?? []).flatMap(codeIn);
}
const plainCode = (text: string) => codeIn(parser.parse(text) as MdastNode);

/** The code blocks as they are drawn: part by part, with the end of the text completed. */
function drawnCode(plan: StreamPlan, content: string): string[] {
  const parts = plan.parts(content);
  return parts.flatMap((part, i) => {
    const tree = parser.parse(part.text) as MdastNode;
    if (i === parts.length - 1) remarkOpenEnd({ label: content.startsWith("](", plan.length) })(tree, part.text);
    return codeIn(tree);
  });
}

function check(doc: string): string | null {
  const plan = new StreamPlan("", true);
  for (let end = 1; end <= doc.length; end += 1) {
    const content = doc.slice(0, end);
    // Every other character comes after a pause: then nothing of the code is left out.
    const late = end % 2 === 0;
    plan.update(content, LIVE, end * 1000);
    if (late) plan.update(content, LIVE, end * 1000 + HOLD_MS + 1);
    const drawn = drawnCode(plan, content);
    const wanted = plainCode(content.slice(0, plan.length));
    if (JSON.stringify(drawn) !== JSON.stringify(wanted)) return `${JSON.stringify(content.slice(0, plan.length))}\ndrawn  ${JSON.stringify(drawn)}\nwanted ${JSON.stringify(wanted)}`;
    if (!late) continue;
    const all = plainCode(content).filter((code) => code.trim());
    const shown = drawn.filter((code) => code.trim());
    if (JSON.stringify(shown) !== JSON.stringify(all)) return `after the wait: ${JSON.stringify(content)}\nshown ${JSON.stringify(shown)}\nall   ${JSON.stringify(all)}`;
  }
  return null;
}

const CODE = 'const _config = `a ** b`;\n\nif (a * b > __dirname) [x](y);\n| not | a table |\n- [ ] no list\n``\necho "$USER" _config ~~x';
const indent = (text: string, by: string) => text.split("\n").map((line) => (line ? by + line : line)).join("\n");
const FIXED: Record<string, string> = {
  "backtick fence": `Run **this** now:\n\n\`\`\`sh\n${CODE}\n\`\`\`\n\nDone _well_.`,
  "tilde fence": `Run:\n~~~\n${CODE}\n~~~\nDone.`,
  "long fence": `Run:\n\n\`\`\`\`md\n\`\`\`js\n${CODE}\n\`\`\`\n\`\`\`\`\n\nDone.`,
  "backticks in a tilde fence": "~~~md\nfirst\n```js\nabc\n```\n~~~\nEnd.",
  "tildes in a backtick fence": "```txt\nfirst\n~~~suffix\n~~~\n```\nEnd.",
  "indented code": `Run this:\n\n${indent(CODE, "    ")}\n\nAll done.`,
  "indented with tabs": `Run this:\n\n${indent(CODE, "\t")}\n\nAll done.`,
  "indented after a rule": "Run:\n\n---\n    echo first\n    echo **flag\n\nEnd.",
  "indented after an underlined heading": "Commands\n========\n    echo first\n    echo ~~flag\n\nEnd.",
  "indented after a heading": "## Commands\n    echo __flag",
  "indented after a table": "| a | b |\n| - | - |\n| c | d |\n\n    echo **flag",
  "indented after HTML": "<div>\nx\n</div>\n\n    echo **flag",
  "fence in a list": `1. Run:\n\n   \`\`\`sh\n${indent(CODE, "   ")}\n   \`\`\`\n2. Ship.`,
  "indented code in a list": `- Run:\n\n${indent(CODE, "      ")}\n\n- Ship.`,
  "code right after a list marker": "-     echo **flag\n- next",
  "fence in a quote": `> Run:\n>\n> \`\`\`sh\n${CODE.split("\n").map((line) => `> ${line}`).join("\n")}\n> \`\`\`\n\nDone.`,
  "fence in a quote in a list": "- a\n  > ~~~\n  > echo **x\n  > ```\n  > ~~~\n- b",
  "two blocks": `\`\`\`ts\n${CODE}\n\`\`\`\n\n\`\`\`\n${CODE}\n\`\`\`\n`,
  "a footnote": "Text[^1] here.\n\n    echo **a\n\n[^1]: note\n\n        echo __b",
};

describe("code is literal at every length", () => {
  for (const [name, doc] of Object.entries(FIXED)) test(name, () => expect(check(doc)).toBeNull());

  const LINES = ["text **bo", "a `b", "is *it", "see [the li", "[x](http", "---", "***", "===", "--", "# Head **x", "    echo **f", "    ~~x", "      deep `y", "\t_tab **z", "", "", "", "- item", "- ", "  more **q", "1. one", "   ```sh", "```", "```js", "~~~", "~~~md", "``", "> quote **a", "> ```", ">     code **b", "> ", "| a | b |", "| - | - |", "| **c | d |", "<!-- c -->", "<div>", "</div>", "- [ ] n", "-     code **i", "  ~~~", "    ---", "    - ", "    ```", "$ x _y", "*", "  ", "[a]: http://x", "[^1]: note", "导入**最大", "- 按 `Esc"];
  test("random documents", () => {
    let seed = Number(process.env.FUZZ_SEED ?? 389);
    const random = (below: number) => (seed = (seed * 16807) % 2147483647) % below;
    const failures: string[] = [];
    for (let i = 0; i < Number(process.env.FUZZ_CASES ?? 300); i += 1) {
      const doc = Array.from({ length: 2 + random(6) }, () => (random(5) === 0 ? "> " : "") + (random(6) === 0 ? "  " : "") + LINES[random(LINES.length)]).join("\n");
      const failure = check(doc);
      if (failure) failures.push(failure);
    }
    if (failures.length > 0) throw new Error(`${failures.length} documents\n${failures.sort((a, b) => a.length - b.length).slice(0, 12).join("\n\n")}`);
  }, 120_000);
});
