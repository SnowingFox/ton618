import type { Metadata } from "next"
import { connection } from "next/server"
import { AD_TOPICS } from "@ton618/core/ads/ad-topics"
import { COPIES_NOTICE, serverKeepsCopies } from "@ton618/core/cloud/copies-notice"

import { Container } from "@/components/site/primitives"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { ISSUES_URL } from "@/lib/site"

export const metadata: Metadata = {
  title: "Privacy: ads and Cloud · 隐私说明：广告和 Cloud",
  description: "What TON 618 sends when it shows an ad or runs a thread in Cloud, to whom, and how to avoid it.",
}

type Block = { heading: string; body: string[] }

const EN: Block[] = [
  {
    heading: "In short",
    body: [
      "After an answer finishes, the web app at ton618.ai-skills.sh may show one ad just above the message box. The ads come from Gravity (trygravity.com).",
      "Your message is never sent to Gravity or to an advertiser. For an ad we send one broad topic from a fixed list.",
    ],
  },
  {
    heading: "When an ad can appear",
    body: [
      "An ad can appear only after the latest reply to a message you sent in a thread you created that nobody else can see. Never in captain chats, workstreams, shared threads or side threads.",
      "Real ads are not shown in the EU, the EEA, Switzerland, the UK and the US, or when we can't tell the country. You may see a sample ad there; it is part of the app and sends nothing.",
    ],
  },
  {
    heading: "What is sent, word for word",
    body: [
      "Our server looks for known words in your message, such as “deploy” or “database”, and picks one topic from the list below. If no topic fits, nothing is sent. Nothing is sent either if the message touches health, money, faith, politics, law, relationships or children. We go by known words, so we can miss one; even then only a phrase from the list is sent.",
      "Gravity receives from our server: that topic, a new random number, the word “anonymous” in place of a user name, the name of the ad place (“web-chat-below-answer”), our account key, and the name and settings of their software.",
      "Gravity does not receive: your message, the answer, your files, your name or email, your account or thread number, your IP address, your country, or anything about your browser or device.",
    ],
  },
  {
    heading: "When you see or click an ad",
    body: [
      "When at least half of an ad has been on your screen for a second, with this tab open in front of you, our server tells Gravity that this ad was seen. Your browser does not contact Gravity or the advertiser for this. We load no pictures or scripts from them.",
      "When you click an ad, your browser opens Gravity’s page, which sends you on to the advertiser. Both then see what any website sees: your IP address, your browser and the time. They may use cookies. Their own privacy rules apply there.",
    ],
  },
  {
    heading: "What we keep",
    body: ["The number of the answer, your account number and the day, so that an answer asks only once and the daily limits hold. We need this for two days. Older entries are deleted the next time our server asks for an ad for anyone; until then they stay. We do not store the topic."],
  },
  {
    heading: "How to avoid ads",
    body: [
      "If you don’t click, the advertiser learns nothing about you. Turn off “Ads above the message box” in Settings → General to hide all ads, including samples, on all your devices. Our server will then stop looking for a topic in your messages. The desktop app and your own server have no ads.",
    ],
  },
]

const ZH: Block[] = [
  {
    heading: "简单说",
    body: [
      "回答完成后，ton618.ai-skills.sh 的网页版可能会在输入框正上方显示一条广告。广告来自 Gravity（trygravity.com）。",
      "你的消息不会发给 Gravity，也不会发给广告主。为了显示广告，我们只发送固定列表里的一个宽泛主题。",
    ],
  },
  {
    heading: "什么时候会出现",
    body: [
      "只有当最新一条回答是对你所发消息的回复，且对话由你创建、只有你能看到时，才可能显示广告。Captain 对话、Workstream、共享的对话和侧边对话里都不会有。",
      "在欧盟、欧洲经济区、瑞士、英国和美国，或者判断不出国家时，不显示真实广告。这些地方可能会看到一条示例广告，它是应用自带的，不发送任何内容。",
    ],
  },
  {
    heading: "具体发送什么",
    body: [
      "我们的服务器会在你的消息里找一些已知的词，比如“部署”“数据库”，然后从下面的列表里选一个主题。没有合适的主题，就什么都不发。消息涉及健康、金钱、信仰、政治、法律、感情或孩子时，也什么都不发。这是按已知的词来判断的，可能会漏掉；即使漏掉，发出去的也只是列表里的一句话。",
      "Gravity 从我们的服务器收到的是：这个主题、一个新的随机编号、代替用户名的单词 “anonymous”、广告位的名称（“web-chat-below-answer”）、我们的账号密钥，以及他们软件的名称和设置。",
      "Gravity 收不到：你的消息、AI 的回答、你的文件、名字和邮箱、账号和对话的编号、IP 地址、所在国家，以及浏览器和设备的任何信息。",
    ],
  },
  {
    heading: "看到或点击广告时",
    body: [
      "你正看着这个标签页，而且广告至少有一半在屏幕上停留了一秒后，由我们的服务器告诉 Gravity 这条广告被看到了。你的浏览器不会为此联系 Gravity 或广告主，我们也不加载他们的图片和脚本。",
      "点击广告后，你的浏览器会打开 Gravity 的页面，再跳转到广告主的网站。这时双方都能看到普通网站能看到的信息：你的 IP 地址、浏览器和访问时间，也可能使用 Cookie。那里适用他们自己的隐私规则。",
    ],
  },
  {
    heading: "我们保留什么",
    body: ["回答的编号、你的账号编号和日期，用来保证每条回答只请求一次，并控制每天的数量。这些记录我们只需要两天；更早的记录会在服务器下一次为任何人请求广告时删除，在那之前会一直保留。我们不保存主题。"],
  },
  {
    heading: "怎么避开广告",
    body: ["不点击，广告主就不会知道关于你的任何信息。在“Settings → General”里关闭“Ads above the message box”，就能在所有设备上隐藏广告，包括示例广告。我们的服务器也会停止从你的消息里查找主题。桌面版和自己部署的服务器没有广告。"],
  },
]

const CLOUD = {
  en: "If you run a thread in Cloud on ton618.ai-skills.sh, your code, your messages to the agent and the files it makes are on machines of Agent37 (agent37.com) in the United States. When a sandbox is deleted, Agent37 keeps a backup copy for 7 days. If you don’t use Cloud, nothing goes to Agent37.",
  zh: "如果你在 ton618.ai-skills.sh 上用 Cloud 运行对话，你的代码、你发给 AI 的消息和它生成的文件会在 Agent37（agent37.com）位于美国的机器上。沙盒删除后，Agent37 还会保留一份备份 7 天。不使用 Cloud，就不会有任何内容发给 Agent37。",
}

function Cloud({ lang, title, body }: { lang: "en" | "zh-CN"; title: string; body: string[] }) {
  return (
    <section lang={lang} className="max-w-[68ch]">
      <h2 className="text-[28px] leading-tight font-[550] tracking-[-0.03em]">{title}</h2>
      {body.map((p) => (
        <p key={p} className="mt-4 text-[15px] leading-7 text-pretty text-muted-foreground">
          {p}
        </p>
      ))}
    </section>
  )
}

function Article({ lang, title, since, blocks, topics, contact }: { lang: "en" | "zh-CN"; title: string; since: string; blocks: Block[]; topics: string; contact: React.ReactNode }) {
  return (
    <article lang={lang} className="max-w-[68ch]">
      <h2 className="text-[28px] leading-tight font-[550] tracking-[-0.03em]">{title}</h2>
      <p className="mt-2 text-[14px] text-muted-foreground">{since}</p>
      {blocks.map((block) => (
        <section key={block.heading} className="mt-8">
          <h3 className="text-[16px] font-medium">{block.heading}</h3>
          {block.body.map((p) => (
            <p key={p} className="mt-2 text-[15px] leading-7 text-pretty text-muted-foreground">
              {p}
            </p>
          ))}
        </section>
      ))}
      <section className="mt-8">
        <h3 className="text-[16px] font-medium">{topics}</h3>
        <ul className="mt-2 grid gap-x-8 text-[14px] leading-7 text-muted-foreground sm:grid-cols-2" lang="en">
          {AD_TOPICS.map((topic) => (
            <li key={topic}>{topic}</li>
          ))}
        </ul>
      </section>
      <p className="mt-8 text-[15px] leading-7 text-muted-foreground">{contact}</p>
    </article>
  )
}

const link = "font-medium text-foreground underline underline-offset-4 hover:opacity-70"

export default async function PrivacyPage() {
  await connection() // asked for each visitor: the switch for copies is the server's, and it can change without a new build
  const copies = await serverKeepsCopies(process.env.TON618_INTERNAL_SERVER_URL || process.env.TON618_SERVER_URL)
  return (
    <>
      <SiteHeader />
      <main id="main">
        <Container className="pt-16 sm:pt-[72px]">
          <h1 className="text-[40px] leading-[1.04] font-[500] tracking-[-0.045em] sm:text-[56px]">
            Privacy: ads and Cloud
          </h1>
          <p className="mt-4 text-[15px] text-muted-foreground">
            This page is about{" "}
            <a href="#ads" className={link}>
              ads
            </a>{" "}
            and{" "}
            <a href="#cloud" className={link}>
              Cloud
            </a>{" "}
            only.{" "}
            <a href="#zh" className={link} lang="zh-CN">
              中文
            </a>
          </p>
          <div className="mt-14 flex flex-col gap-20">
            <div id="ads" className="scroll-mt-24">
              <Article
                lang="en"
                title="What happens when you see an ad"
                since="Since 23 December 2026"
                blocks={EN}
                topics="Every topic there is"
                contact={
                  <>
                    Questions?{" "}
                    <a href={ISSUES_URL} className={link}>
                      Open an issue
                    </a>
                    . Issues are public, so leave out anything private.
                  </>
                }
              />
            </div>
            <div id="cloud" className="scroll-mt-24">
              <Cloud lang="en" title="What happens when you use Cloud" body={copies ? [CLOUD.en, COPIES_NOTICE.en] : [CLOUD.en]} />
            </div>
            <div id="zh" className="scroll-mt-24">
              <Article
                lang="zh-CN"
                title="隐私说明：广告"
                since="自 2026 年 12 月 23 日起"
                blocks={ZH}
                topics="全部主题（按原文发送）"
                contact={
                  <>
                    有问题可以{" "}
                    <a href={ISSUES_URL} className={link}>
                      提一个 issue
                    </a>
                    。issue 是公开的，请不要写私人信息。
                  </>
                }
              />
            </div>
            <Cloud lang="zh-CN" title="隐私说明：Cloud" body={copies ? [CLOUD.zh, COPIES_NOTICE.zh] : [CLOUD.zh]} />
          </div>
        </Container>
      </main>
      <SiteFooter />
    </>
  )
}
