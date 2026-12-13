import { describe, expect, test } from "bun:test"
import { inferModelMaker, normalizeModelMaker } from "./model-logo"

describe("inferModelMaker", () => {
  test("maps display names and ids to makers", () => {
    expect(inferModelMaker("Claude Opus 5.5")).toBe("anthropic")
    expect(inferModelMaker("anthropic/claude-opus-5-5")).toBe("anthropic")
    expect(inferModelMaker("openrouter/anthropic/claude-sonnet-5-5")).toBe("anthropic")
    expect(inferModelMaker("Sonnet 5.5")).toBe("anthropic")
    expect(inferModelMaker("GPT-6.3 Astra")).toBe("openai")
    expect(inferModelMaker("openai/o3-mini")).toBe("openai")
    expect(inferModelMaker("cursor/gpt-5.2-codex")).toBe("openai")
    expect(inferModelMaker("google/gemini-3-pro")).toBe("google")
    expect(inferModelMaker("xai/grok-4.7")).toBe("xai")
    expect(inferModelMaker("Grok 4.6")).toBe("xai")
    expect(inferModelMaker("deepseek/deepseek-v4.1-flash")).toBe("deepseek")
    expect(inferModelMaker("qwen/qwen3-coder")).toBe("qwen")
    expect(inferModelMaker("moonshotai/kimi-k2")).toBe("kimi")
    expect(inferModelMaker("zai/glm-4.7")).toBe("zai")
    expect(inferModelMaker("MiniMax M2")).toBe("minimax")
    expect(inferModelMaker("cursor/composer-2")).toBe("cursor")
  })

  test("unknown or empty models have no maker", () => {
    expect(inferModelMaker("")).toBeUndefined()
    expect(inferModelMaker(undefined)).toBeUndefined()
    expect(inferModelMaker("Cloud machines")).toBeUndefined()
    expect(inferModelMaker("my-local/llama-3")).toBeUndefined()
    expect(inferModelMaker("Other (3)")).toBeUndefined()
  })
})

describe("normalizeModelMaker", () => {
  test("maps catalog maker ids", () => {
    expect(normalizeModelMaker("moonshotai")).toBe("kimi")
    expect(normalizeModelMaker("xai")).toBe("xai")
    expect(normalizeModelMaker("Z.ai")).toBe("zai")
    expect(normalizeModelMaker("acme")).toBeUndefined()
  })
})
