import type { HarnessId } from "@ton618/core";

export const CHAT_CHIP_SIZE =
  "in-data-[slot=conversation-column]:h-5 in-data-[slot=conversation-column]:py-0 in-data-[slot=conversation-column]:text-[12px] in-data-[slot=conversation-column]:leading-5 in-data-[slot=conversation-column]:[&_svg]:size-3";

export const INLINE_ENTITY_CHIP_CLASS =
  CHAT_CHIP_SIZE + " mx-0.5 inline-flex max-w-full shrink-0 cursor-pointer items-center gap-1 rounded-[4px] px-1 py-0.5 align-baseline text-[inherit] leading-none font-medium text-[var(--text-link)] no-underline whitespace-nowrap outline-none transition-colors hover:bg-secondary/60 hover:underline decoration-[var(--text-link)]/50 underline-offset-3 focus-visible:ring-1 focus-visible:ring-ring/40";

/**
 * Infer a `@ton618/ui` `ProviderLogo` identifier from a raw model key (and
 * optional harness fallback). Checks model family before route prefixes so
 * e.g. `openrouter/anthropic/claude-sonnet-4-6` resolves to `anthropic`.
 */
export function inferModelBrand(
  modelKey?: string,
  harness?: HarnessId | string,
): string {
  const m = (modelKey ?? "").trim().toLowerCase();
  if (m) {
    if (
      m.includes("claude") ||
      m.includes("anthropic") ||
      m.includes("opus") ||
      m.includes("sonnet") ||
      m.includes("haiku")
    ) {
      return "anthropic";
    }
    if (
      m.includes("gpt") ||
      m.includes("openai") ||
      m.includes("codex") ||
      /\bo[1-9](?:$|[-._/\s])/.test(m)
    ) {
      return "openai";
    }
    if (m.includes("gemini") || m.includes("google")) return "google";
    if (m.includes("deepseek")) return "deepseek";
    if (m.includes("grok") || m.includes("xai") || m.includes("x-ai")) {
      return "grok";
    }
    if (m.includes("qwen") || m.includes("tongyi")) return "qwen";
    if (m.includes("kimi") || m.includes("moonshot")) return "kimi";
    if (
      m.includes("glm") ||
      m.includes("zai") ||
      m.includes("z.ai") ||
      m.includes("zhipu")
    ) {
      return "zai";
    }
    if (m.includes("minimax")) return "minimax";
    if (m.includes("mistral")) return "mistral";
    if (
      m.startsWith("cursor/") ||
      m.includes("composer") ||
      m.includes("muse")
    ) {
      return "cursor";
    }
  }
  switch (harness) {
    case "claude-code":
      return "anthropic";
    case "codex":
      return "openai";
    case "opencode":
      return "opencode";
    default:
      return "custom";
  }
}

export function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id;
}

export function shortRepoName(repo: string | undefined): string {
  if (!repo) return "";
  const slash = repo.lastIndexOf("/");
  return slash >= 0 && slash < repo.length - 1 ? repo.slice(slash + 1) : repo;
}
