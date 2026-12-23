// Package adtopic turns a message into one broad topic for an ad request, or none. The topic is
// always one of the fixed phrases below, so nothing a person wrote can be part of it.
package adtopic

import (
	"regexp"
	"strings"
)

type topic struct {
	phrase string
	// latin matches whole words; han are Chinese words, which have no word boundaries.
	latin *regexp.Regexp
	han   []string
}

func words(list string) *regexp.Regexp {
	return regexp.MustCompile(`\b(?:` + list + `)\b`)
}

// The phrases are public: the privacy page lists them, and the web host sends no other
// (packages/core/ads/ad-topics.ts; a test keeps both lists the same). All are about software and
// making things. Never add one that says something about a person.
var topics = []topic{
	{"Hosting and deploying a web app", words(`deploy(?:s|ed|ing|ment|ments)?|hosting|vercel|netlify|serverless|vps|nginx`), []string{"部署", "托管"}},
	{"Databases for a web app", words(`databases?|postgres(?:ql)?|mysql|sqlite|mongodb|redis|supabase|sql`), []string{"数据库"}},
	{"User sign-in and authentication", words(`auth|oauth|sso|login|log-in|sign-?in|authentication|passkeys?`), []string{"登录", "登陆", "鉴权"}},
	{"Online payments and subscriptions", words(`payment gateway|stripe|checkout page|billing page|paywall`), []string{"支付接口", "支付功能", "收银台"}},
	{"Building a mobile app", words(`ios|android|swiftui|kotlin|flutter|react native|mobile app`), []string{"手机应用", "移动端", "安卓"}},
	{"Tools for building AI agents", words(`ai agents?|llms?|openai|anthropic|embeddings?|langchain|chatbots?|mcp|prompts?`), []string{"智能体", "大模型", "提示词"}},
	{"Automated testing for a web app", words(`unit tests?|e2e|end-to-end|playwright|cypress|jest|vitest|selenium|test suite`), []string{"自动化测试", "单元测试", "端到端"}},
	{"Data analysis and dashboards", words(`dashboards?|analytics|pandas|bigquery|data analysis`), []string{"数据分析", "数据看板"}},
	{"Monitoring errors in a production app", words(`monitoring|sentry|observability|datadog|grafana|alerting|error tracking`), []string{"监控", "告警"}},
	{"Building a website", words(`websites?|landing pages?|web pages?|homepage|wordpress|tailwind|css|html|next\.?js|react|vue|frontend|front-end`), []string{"网站", "网页", "官网", "前端", "落地页"}},
	{"APIs and integrations", words(`rest api|graphql|webhooks?|api integration|sdk|openapi`), []string{"接口对接", "开放接口"}},
	{"Search for a website or app", words(`elasticsearch|algolia|full-text search|site search|vector search`), []string{"全文搜索", "站内搜索"}},
	{"Sending email from an app", words(`smtp|transactional emails?|email templates?|newsletters?`), []string{"发邮件", "邮件模板"}},
	{"File storage and uploads", words(`object storage|file uploads?|s3|cdn|blob storage`), []string{"对象存储", "文件上传"}},
	{"Continuous integration and delivery", words(`ci|ci/cd|github actions|pipelines?|release automation`), []string{"持续集成", "流水线"}},
	{"Code review and pull requests", words(`code reviews?|pull requests?|merge requests?|linters?|eslint`), []string{"代码审查", "代码评审"}},
	{"Cloud infrastructure", words(`aws|gcp|azure|terraform|kubernetes|k8s|docker|load balancer`), []string{"云服务器", "基础设施", "容器"}},
	{"Security testing for software", words(`vulnerabilit(?:y|ies)|xss|csrf|penetration test|dependency audit`), []string{"漏洞", "安全测试"}},
	{"Online shops and e-commerce", words(`shopify|e-commerce|ecommerce|online shop|online store|woocommerce`), []string{"电商", "网店"}},
	{"Design tools and user interfaces", words(`figma|design system|ui design|ux|wireframes?|mockups?`), []string{"界面设计", "设计稿"}},
	{"Images and graphics", words(`image generation|illustrations?|logo design|photoshop|svg`), []string{"生成图片", "插画"}},
	{"Video editing and streaming", words(`video editing|ffmpeg|video streaming|subtitles?|remotion`), []string{"视频剪辑", "剪视频", "字幕"}},
	{"Audio, speech and transcription", words(`text to speech|speech to text|transcription|voiceover|podcasts?`), []string{"语音合成", "语音识别", "配音"}},
	{"Translation and localization", words(`i18n|localization|translations?|multilingual`), []string{"国际化", "多语言"}},
	{"Browser automation and web scraping", words(`web scraping|scrapers?|crawlers?|puppeteer|browser automation`), []string{"爬虫", "浏览器自动化"}},
	{"Workflow automation", words(`zapier|n8n|workflow automation|cron jobs?|airflow`), []string{"工作流自动化", "定时任务"}},
	{"Project management for a software team", words(`jira|kanban|roadmap|sprint planning|project management`), []string{"项目管理", "需求排期"}},
	{"Documentation and technical writing", words(`readme|documentation|technical writing|changelog`), []string{"技术文档", "使用手册"}},
	{"Spreadsheets and documents", words(`excel|spreadsheets?|google sheets|powerpoint|slide deck`), []string{"电子表格", "幻灯片"}},
	{"Games and game development", words(`unity|unreal|godot|game development|pixel art`), []string{"游戏开发"}},
}

// personal: a message that touches health, money, faith, politics, law, relationships or children
// gets no topic at all, whatever else it is about.
var personal = topic{
	latin: words(`doctors?|hospitals?|diseases?|illness|cancer|hiv|diabetes|medicines?|medications?|medical|patients?|therap(?:y|ist)|depress(?:ed|ion)|anxiety|suicid(?:e|al)|pregnan(?:t|cy)|abortion|addict(?:ed|ion)?|disabilit(?:y|ies)|diagnos(?:is|ed)|` +
		`salar(?:y|ies)|debts?|loans?|mortgages?|bankrupt(?:cy)?|tax(?:es)?|gambl(?:e|ing)|casinos?|betting|insurance|pensions?|credit scores?|laid off|` +
		`church|mosque|temple|religio(?:n|us)|pray(?:er)?|bible|quran|muslims?|christians?|jew(?:s|ish)?|hindus?|buddhis[tm]s?|` +
		`politic(?:s|al)|elections?|president|protests?|communis[tm]|democrats?|republicans?|` +
		`lawyers?|attorneys?|lawsuits?|court|police|arrest(?:ed)?|criminal|immigration|visa|asylum|` +
		`divorced?|marriage|married|girlfriend|boyfriend|wife|husband|dating|sex(?:ual|uality)?|gay|lesbian|transgender|porn|` +
		`my (?:son|daughter|kids?|child(?:ren)?|mother|father|mom|dad)`),
	han: []string{"医生", "医院", "疾病", "癌", "糖尿病", "药物", "患者", "抑郁", "焦虑", "自杀", "怀孕", "流产", "残疾", "确诊", "病历",
		"工资", "薪资", "欠债", "债务", "贷款", "房贷", "破产", "报税", "赌", "保险", "养老金", "裁员",
		"宗教", "教堂", "清真寺", "寺庙", "祈祷", "圣经", "古兰经", "佛教", "基督", "穆斯林",
		"政治", "选举", "总统", "主席", "抗议", "政党",
		"律师", "诉讼", "法院", "警察", "被捕", "犯罪", "移民", "签证",
		"离婚", "结婚", "女朋友", "男朋友", "老婆", "老公", "妻子", "丈夫", "恋爱", "性生活", "同性恋", "色情",
		"我儿子", "我女儿", "我孩子", "我妈", "我爸"},
}

func (t topic) hits(lower string) int {
	n := len(t.latin.FindAllString(lower, -1))
	for _, w := range t.han {
		n += strings.Count(lower, w)
	}
	return n
}

// scanned is how much of a message is searched for a topic; a long paste says little about it.
const scanned = 2000

// For returns the topic most of the message's known words belong to, or "" when it has none or is
// about something personal.
func For(message string) string {
	lower := strings.ToLower(message)
	if personal.hits(lower) > 0 {
		return ""
	}
	if runes := []rune(lower); len(runes) > scanned {
		lower = string(runes[:scanned])
	}
	best, most := "", 0
	for _, t := range topics {
		if n := t.hits(lower); n > most {
			best, most = t.phrase, n
		}
	}
	return best
}

// Phrases lists every topic there is.
func Phrases() []string {
	out := make([]string, len(topics))
	for i, t := range topics {
		out[i] = t.phrase
	}
	return out
}
