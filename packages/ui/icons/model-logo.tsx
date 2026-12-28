import * as React from "react"
import { cn } from "../lib/utils"
import { ProviderLogo, type BrandLogoProps } from "./logos"

/*
 * Maker logo for a model name. Every place that shows a model name or id
 * (`Claude Opus 5.5`, `anthropic/claude-opus-5-5`, `openrouter/x-ai/grok-4`)
 * puts this in front of it, so the maker reads before the name.
 */

export type ModelMaker =
  | "anthropic"
  | "openai"
  | "google"
  | "xai"
  | "deepseek"
  | "qwen"
  | "kimi"
  | "zai"
  | "minimax"
  | "mistral"
  | "cursor"

/** Catalog `maker` ids and route prefixes that name a maker directly. */
const MAKER_ALIASES: Record<string, ModelMaker> = {
  anthropic: "anthropic",
  claude: "anthropic",
  openai: "openai",
  google: "google",
  gemini: "google",
  xai: "xai",
  "x-ai": "xai",
  "x.ai": "xai",
  grok: "xai",
  deepseek: "deepseek",
  qwen: "qwen",
  alibaba: "qwen",
  tongyi: "qwen",
  dashscope: "qwen",
  kimi: "kimi",
  moonshot: "kimi",
  moonshotai: "kimi",
  zai: "zai",
  "z-ai": "zai",
  "z.ai": "zai",
  zhipu: "zai",
  zhipuai: "zai",
  glm: "zai",
  chatglm: "zai",
  bigmodel: "zai",
  minimax: "minimax",
  mistral: "mistral",
  mistralai: "mistral",
  cursor: "cursor",
}

function inferMakerFromSegment(segment: string): ModelMaker | undefined {
  if (!segment) return undefined
  const m = segment.replace(/openai[-_]compat(?:ible)?/g, "")
  if (/claude|anthropic|\bopus\b|opus[-\s]?\d|sonnet|haiku|\bfable\b/.test(m)) return "anthropic"
  if (/gpt|openai|codex|chatgpt|(?:^|[\s\-_/.@])o[1-9](?:$|[\s\-_/.@])/.test(m)) return "openai"
  if (/gemini|gemma|google/.test(m)) return "google"
  if (/deepseek/.test(m)) return "deepseek"
  if (/grok|\bxai\b|x-ai|x\.ai/.test(m)) return "xai"
  if (/qwen|qwq|tongyi|dashscope/.test(m)) return "qwen"
  if (/kimi|moonshot/.test(m)) return "kimi"
  if (/glm|\bzai\b|z-ai|z\.ai|zhipu/.test(m)) return "zai"
  if (/minimax/.test(m)) return "minimax"
  if (/mistral|codestral|devstral|magistral/.test(m)) return "mistral"
  if (/\bcomposer\b|\bmuse\b|\bcursor\b/.test(m)) return "cursor"
  return undefined
}

/**
 * Infer the maker from a model name, key or id. The model family wins over a
 * route prefix, so `openrouter/anthropic/claude-sonnet-5-5` is Anthropic and
 * `cursor/gpt-5.2` is OpenAI. Undefined when the maker is unknown.
 */
export function inferModelMaker(model?: string | null): ModelMaker | undefined {
  const m = (model ?? "").trim().toLowerCase()
  if (!m) return undefined
  const parts = m.split("/")
  const tail = parts[parts.length - 1]?.trim() ?? ""
  const fromTail = inferMakerFromSegment(tail)
  if (fromTail) return fromTail
  for (let i = parts.length - 2; i >= 0; i -= 1) {
    const fromPrefix = normalizeModelMaker(parts[i])
    if (fromPrefix) return fromPrefix
  }
  return undefined
}

/** Normalize a catalog `maker` / provider id to a known maker, if it is one. */
export function normalizeModelMaker(maker?: string | null): ModelMaker | undefined {
  const k = (maker ?? "").trim().toLowerCase()
  return k && Object.hasOwn(MAKER_ALIASES, k) ? MAKER_ALIASES[k] : undefined
}

/**
 * Fallback for a model whose maker is unknown: a plain cube outline, so the
 * name keeps the same leading slot as every other model.
 */
export function UnknownModelLogo({
  size = 16,
  mono: _mono,
  className,
  ...props
}: BrandLogoProps): React.JSX.Element {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 24 24"
      width={size}
      height={size}
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinejoin="round"
      strokeLinecap="round"
      aria-hidden="true"
      data-maker="unknown"
      className={cn("shrink-0", className)}
      {...props}
    >
      <path d="M12 2.75 20.25 7.5v9L12 21.25 3.75 16.5v-9L12 2.75z" />
      <path d="M3.75 7.5 12 12.25l8.25-4.75M12 12.25v9" />
    </svg>
  )
}

export interface ModelLogoProps extends BrandLogoProps {
  /** Model name, key or id (`Claude Opus 5.5`, `anthropic/claude-opus-5-5`). */
  model?: string | null
  /** Catalog maker id when known (`anthropic`, `moonshotai`); wins over inference. */
  maker?: string | null
}

const PASSTHROUGH_BRANDS = new Set(["opencode", "claude-code", "codex", "openrouter", "magpie"])

/** Maker logo for a model; a neutral cube when the maker is unknown. */
export function ModelLogo({ model, maker, ...props }: ModelLogoProps): React.JSX.Element {
  const resolved = normalizeModelMaker(maker) ?? inferModelMaker(model) ?? normalizeModelMaker(model)
  if (!resolved) {
    // A non-maker brand the caller already picked (a harness such as `opencode`) keeps its logo.
    const brand = maker?.trim().toLowerCase()
    if (brand && PASSTHROUGH_BRANDS.has(brand)) return <ProviderLogo provider={brand} data-maker={brand} {...props} />
    return <UnknownModelLogo {...props} />
  }
  return <ProviderLogo provider={resolved} data-maker={resolved} {...props} />
}

export interface ModelNameProps extends Omit<React.HTMLAttributes<HTMLSpanElement>, "children"> {
  /** Text to show (display name or raw id). */
  name: React.ReactNode
  /** What to infer the maker from; defaults to `name` when it is a string. */
  model?: string | null
  maker?: string | null
  /** Logo size in px; pick per context (11 meta lines, 12–13 rows, 14 lists). */
  size?: number
  mono?: boolean
  logoClassName?: string
  nameClassName?: string
}

/** `[maker logo] name`, truncating the name and never the logo. */
export function ModelName({
  name,
  model,
  maker,
  size = 12,
  mono = true,
  className,
  logoClassName,
  nameClassName,
  ...props
}: ModelNameProps): React.JSX.Element {
  const source = model ?? (typeof name === "string" ? name : undefined)
  return (
    <span
      data-slot="model-name"
      className={cn("inline-flex min-w-0 items-center gap-1.5", className)}
      {...props}
    >
      <ModelLogo model={source} maker={maker} size={size} mono={mono} className={logoClassName} />
      <span className={cn("min-w-0 truncate", nameClassName)}>{name}</span>
    </span>
  )
}
