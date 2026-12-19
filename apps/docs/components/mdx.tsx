import defaultMdxComponents from "fumadocs-ui/mdx"
import { ImageZoom } from "fumadocs-ui/components/image-zoom"
import { Step, Steps } from "fumadocs-ui/components/steps"
import { Tab, Tabs } from "fumadocs-ui/components/tabs"
import { Accordion, Accordions } from "fumadocs-ui/components/accordion"
import { AppWindow, Github, Globe, KeyRound, MessageCircle, Terminal } from "lucide-react"
import { LarkLogo } from "@galaxia/ui/icons/logos"
import type { MDXComponents } from "mdx/types"

import { Screenshot } from "./screenshot"

export function getMDXComponents(components?: MDXComponents) {
  return {
    ...defaultMdxComponents,
    img: (props) => <ImageZoom {...(props as React.ComponentProps<typeof ImageZoom>)} />,
    Step,
    Steps,
    Tab,
    Tabs,
    Accordion,
    Accordions,
    Screenshot,
    AppWindow,
    Github,
    Globe,
    KeyRound,
    LarkLogo,
    MessageCircle,
    Terminal,
    ...components,
  } satisfies MDXComponents
}

export const useMDXComponents = getMDXComponents

declare global {
  type MDXProvidedComponents = ReturnType<typeof getMDXComponents>
}
