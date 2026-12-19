import type { Metadata } from "next"
import { notFound } from "next/navigation"
import { ArrowUpRight } from "lucide-react"
import {
  DocsBody,
  DocsPage,
  DocsTitle,
  MarkdownCopyButton,
  PageLastUpdate,
  ViewOptionsPopover,
} from "fumadocs-ui/layouts/docs/page"
import { createRelativeLink } from "fumadocs-ui/mdx"

import { getMDXComponents } from "@/components/mdx"
import { APP_URL, gitConfig, sourcePath } from "@/lib/shared"
import { source } from "@/lib/source"

export default async function Page(props: PageProps<"/docs/[[...slug]]">) {
  const params = await props.params
  const page = source.getPage(params.slug)
  if (!page) notFound()

  const { body: MDX, toc } = await page.data.load()
  const markdownUrl = `${page.url}.md`
  const lastModified = page.data.lastModified

  return (
    <DocsPage
      toc={toc}
      full={page.data.full}
      tableOfContent={{
        style: "clerk",
        footer: (
          <div className="mt-6 flex flex-col items-start gap-1 border-t border-fd-border pt-4">
            <MarkdownCopyButton markdownUrl={markdownUrl} className="galaxia-quiet-action">
              Copy page
            </MarkdownCopyButton>
            <a href={APP_URL} target="_blank" rel="noreferrer" className="galaxia-quiet-action inline-flex items-center gap-2 p-2 text-sm">
              <ArrowUpRight className="size-3.5" />
              Open galaxia
            </a>
          </div>
        ),
      }}
    >
      <DocsTitle>{page.data.title}</DocsTitle>
      <div className="flex flex-row items-center gap-2 pb-2">
        <MarkdownCopyButton markdownUrl={markdownUrl}>Copy page</MarkdownCopyButton>
        <ViewOptionsPopover
          markdownUrl={markdownUrl}
          githubUrl={`https://github.com/${gitConfig.user}/${gitConfig.repo}/blob/${gitConfig.branch}/${sourcePath(page.path)}`}
        />
      </div>
      <DocsBody>
        <MDX components={getMDXComponents({ a: createRelativeLink(source, page) })} />
      </DocsBody>
      {lastModified ? <PageLastUpdate date={lastModified} className="mt-12 border-t border-fd-border pt-6 text-[13px]" /> : null}
    </DocsPage>
  )
}

export async function generateStaticParams() {
  return source.generateParams()
}

export async function generateMetadata(props: PageProps<"/docs/[[...slug]]">): Promise<Metadata> {
  const params = await props.params
  const page = source.getPage(params.slug)
  if (!page) notFound()
  return { title: page.data.title, description: page.data.description }
}
