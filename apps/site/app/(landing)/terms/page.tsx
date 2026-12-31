import type { Metadata } from "next"

import { Container } from "@/components/site/primitives"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"

export const metadata: Metadata = {
  title: "Terms: Cloud · 使用规则：Cloud",
  description: "What Cloud on ton618.ai-skills.sh may not be used for.",
}

const TEXT = [
  {
    lang: "en",
    title: "What Cloud is not for",
    body: "Don’t use Cloud to mine cryptocurrency, send spam, attack other systems or spread malware. We may stop a sandbox or close Cloud for an account that does.",
  },
  {
    lang: "zh-CN",
    title: "Cloud 不能用来做什么",
    body: "请不要用 Cloud 挖矿、发送垃圾信息、攻击其他系统或传播恶意软件。如果有账号这样做，我们可能会停止它的沙盒，或者关闭它的 Cloud。",
  },
]

export default function TermsPage() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <Container className="pt-16 sm:pt-[72px]">
          <h1 className="text-[40px] leading-[1.04] font-[500] tracking-[-0.045em] sm:text-[56px]">Terms: Cloud</h1>
          <p className="mt-4 text-[15px] text-muted-foreground">For Cloud on ton618.ai-skills.sh, since 23 December 2026.</p>
          <div className="mt-14 flex flex-col gap-16">
            {TEXT.map((part) => (
              <section key={part.lang} lang={part.lang} className="max-w-[68ch]">
                <h2 className="text-[28px] leading-tight font-[550] tracking-[-0.03em]">{part.title}</h2>
                <p className="mt-4 text-[15px] leading-7 text-pretty text-muted-foreground">{part.body}</p>
              </section>
            ))}
          </div>
        </Container>
      </main>
      <SiteFooter />
    </>
  )
}
