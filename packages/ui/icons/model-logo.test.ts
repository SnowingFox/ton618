import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { CustomProviderLogo, DeepSeekLogo, GeminiLogo, KimiLogo, ProviderLogo, ZaiLogo } from "./logos"
import { inferModelMaker, normalizeModelMaker, type ModelMaker } from "./model-logo"

describe("inferModelMaker", () => {
  test("maps display names and ids to makers", () => {
    expect(inferModelMaker("Claude Opus 5.5")).toBe("anthropic")
    expect(inferModelMaker("anthropic/claude-opus-5-5")).toBe("anthropic")
    expect(inferModelMaker("openrouter/anthropic/claude-sonnet-5-5")).toBe("anthropic")
    expect(inferModelMaker("Sonnet 5.5")).toBe("anthropic")
    expect(inferModelMaker("GPT-6.3 Astra")).toBe("openai")
    expect(inferModelMaker("openai/o3-mini")).toBe("openai")
    expect(inferModelMaker("proxy/o3@200k")).toBe("openai")
    expect(inferModelMaker("cursor/gpt-5.2-codex")).toBe("openai")
    expect(inferModelMaker("google/gemini-3-pro")).toBe("google")
    expect(inferModelMaker("proxy/gemini-4-neon")).toBe("google")
    expect(inferModelMaker("openai-compatible/gemini-4-neon")).toBe("google")
    expect(inferModelMaker("xai/grok-4.7")).toBe("xai")
    expect(inferModelMaker("Grok 4.6")).toBe("xai")
    expect(inferModelMaker("deepseek/deepseek-v4.1-flash")).toBe("deepseek")
    expect(inferModelMaker("gateway/deepseek-v4.1-flash")).toBe("deepseek")
    expect(inferModelMaker("qwen/qwen3-coder")).toBe("qwen")
    expect(inferModelMaker("moonshotai/kimi-k2")).toBe("kimi")
    expect(inferModelMaker("relay/kimi-k3")).toBe("kimi")
    expect(inferModelMaker("relay/kimi-k2.5")).toBe("kimi")
    expect(inferModelMaker("zai/glm-4.7")).toBe("zai")
    expect(inferModelMaker("relay/glm-5.3")).toBe("zai")
    expect(inferModelMaker("relay/glm-5.3-flash")).toBe("zai")
    expect(inferModelMaker("MiniMax M2")).toBe("minimax")
    expect(inferModelMaker("cursor/composer-2")).toBe("cursor")
    expect(inferModelMaker("cursor/custom-model")).toBe("cursor")
  })

  test("unknown or empty models have no maker", () => {
    expect(inferModelMaker("")).toBeUndefined()
    expect(inferModelMaker(undefined)).toBeUndefined()
    expect(inferModelMaker("Cloud machines")).toBeUndefined()
    expect(inferModelMaker("my-local/llama-3")).toBeUndefined()
    expect(inferModelMaker("openai-compatible/my-llama")).toBeUndefined()
    expect(inferModelMaker("proxy/house-model")).toBeUndefined()
    expect(inferModelMaker("constructor/blue")).toBeUndefined()
    expect(inferModelMaker("toString/blue")).toBeUndefined()
    expect(inferModelMaker("__proto__/blue")).toBeUndefined()
    expect(inferModelMaker("Other (3)")).toBeUndefined()
  })
})

describe("normalizeModelMaker", () => {
  test("maps catalog maker ids", () => {
    expect(normalizeModelMaker("moonshotai")).toBe("kimi")
    expect(normalizeModelMaker("xai")).toBe("xai")
    expect(normalizeModelMaker("Z.ai")).toBe("zai")
    expect(normalizeModelMaker("chatglm")).toBe("zai")
    expect(normalizeModelMaker("acme")).toBeUndefined()
    expect(normalizeModelMaker("gateway")).toBeUndefined()
    expect(normalizeModelMaker("openai-compatible")).toBeUndefined()
    expect(normalizeModelMaker("constructor")).toBeUndefined()
    expect(normalizeModelMaker("toString")).toBeUndefined()
    expect(normalizeModelMaker("valueOf")).toBeUndefined()
    expect(normalizeModelMaker("__proto__")).toBeUndefined()
  })
})

describe("ProviderLogo", () => {
  test("renders a distinct brand mark for every ModelMaker instead of the fallback icon", () => {
    const fallback = renderToStaticMarkup(React.createElement(CustomProviderLogo, { size: 14, mono: true }))
    const allMakers: ModelMaker[] = [
      "anthropic", "openai", "google", "deepseek", "xai",
      "qwen", "kimi", "zai", "minimax", "mistral", "cursor",
    ]
    for (const maker of allMakers) {
      const rendered = renderToStaticMarkup(React.createElement(ProviderLogo, { provider: maker, size: 14, mono: true }))
      expect(rendered).not.toBe(fallback)
    }
    expect(renderToStaticMarkup(React.createElement(ProviderLogo, { provider: "google", size: 14, mono: true }))).toBe(
      renderToStaticMarkup(React.createElement(GeminiLogo, { size: 14, mono: true })),
    )
    expect(renderToStaticMarkup(React.createElement(ProviderLogo, { provider: "deepseek", size: 14, mono: true }))).toBe(
      renderToStaticMarkup(React.createElement(DeepSeekLogo, { size: 14, mono: true })),
    )
    expect(renderToStaticMarkup(React.createElement(ProviderLogo, { provider: "zai", size: 14, mono: true }))).toBe(
      renderToStaticMarkup(React.createElement(ZaiLogo, { size: 14, mono: true })),
    )
    expect(renderToStaticMarkup(React.createElement(ProviderLogo, { provider: "kimi", size: 14, mono: true }))).toBe(
      renderToStaticMarkup(React.createElement(KimiLogo, { size: 14, mono: true })),
    )
  })
})
