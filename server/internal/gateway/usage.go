package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/provider"
)

// WireFormat is the model API dialect of an endpoint.
type WireFormat string

const (
	WireAnthropicMessages WireFormat = "anthropic_messages" // POST /v1/messages
	WireOpenAIChat        WireFormat = "openai_chat"        // POST /v1/chat/completions
	WireOpenAIResponses   WireFormat = "openai_responses"   // POST /v1/responses
	WireOther             WireFormat = ""                   // models, count_tokens: no usage
)

// WireFormatFor returns the dialect of a normalized endpoint ("/v1/messages", ...).
func WireFormatFor(endpoint string) WireFormat {
	switch endpoint {
	case "/v1/messages":
		return WireAnthropicMessages
	case "/v1/chat/completions":
		return WireOpenAIChat
	case "/v1/responses":
		return WireOpenAIResponses
	}
	return WireOther
}

// Usage is token usage normalized to Anthropic semantics: InputTokens excludes cache reads
// and cache writes, which are counted separately (OpenAI reports cached tokens inside
// prompt/input tokens; they are subtracted out).
type Usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"` // all cache writes (5-minute + 1-hour)
	// CacheWrite1hTokens is the 1-hour TTL part of CacheWriteTokens (Anthropic
	// cache_creation.ephemeral_1h_input_tokens), billed at 2× the prompt price.
	CacheWrite1hTokens int64 `json:"cacheWrite1hTokens,omitempty"`
	// UpstreamMicros is the cost the provider reports with the usage (OpenRouter's usage.cost, in USD); 0 when it doesn't.
	UpstreamMicros int64 `json:"-"`
}

// upstreamMicros reads a cost in USD. Anything but a positive number is no cost: it must not spoil the token counts.
func upstreamMicros(raw json.RawMessage) int64 {
	r := ParsePrice(strings.Trim(string(raw), `"`))
	if r == nil {
		return 0
	}
	return CostMicros(Usage{OutputTokens: 1}, ModelPrice{Completion: r})
}

// IsZero reports whether no tokens were counted.
func (u Usage) IsZero() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadTokens == 0 && u.CacheWriteTokens == 0
}

type anthropicUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	Cost json.RawMessage `json:"cost"`
}

func (a anthropicUsage) usage() Usage {
	u := Usage{InputTokens: a.InputTokens, OutputTokens: a.OutputTokens,
		CacheReadTokens: a.CacheReadInputTokens, CacheWriteTokens: a.CacheCreationInputTokens, UpstreamMicros: upstreamMicros(a.Cost)}
	if c := a.CacheCreation; c != nil {
		// The split may arrive without the total (or with a total that lags it).
		u.CacheWriteTokens = max(u.CacheWriteTokens, c.Ephemeral5mInputTokens+c.Ephemeral1hInputTokens)
		u.CacheWrite1hTokens = min(max(c.Ephemeral1hInputTokens, 0), u.CacheWriteTokens)
	}
	return u
}

type cacheDetails struct {
	CachedTokens     int64 `json:"cached_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
}

type openAIChatUsage struct {
	PromptTokens        int64           `json:"prompt_tokens"`
	CompletionTokens    int64           `json:"completion_tokens"`
	PromptTokensDetails *cacheDetails   `json:"prompt_tokens_details"`
	Cost                json.RawMessage `json:"cost"`
}

func (o openAIChatUsage) usage() Usage {
	return splitCached(o.PromptTokens, o.CompletionTokens, o.PromptTokensDetails, o.Cost)
}

type responsesUsage struct {
	InputTokens        int64           `json:"input_tokens"`
	OutputTokens       int64           `json:"output_tokens"`
	InputTokensDetails *cacheDetails   `json:"input_tokens_details"`
	Cost               json.RawMessage `json:"cost"`
}

func (o responsesUsage) usage() Usage {
	return splitCached(o.InputTokens, o.OutputTokens, o.InputTokensDetails, o.Cost)
}

func splitCached(input, output int64, d *cacheDetails, cost json.RawMessage) Usage {
	u := Usage{InputTokens: input, OutputTokens: output, UpstreamMicros: upstreamMicros(cost)}
	if d != nil {
		u.CacheReadTokens, u.CacheWriteTokens = d.CachedTokens, d.CacheWriteTokens
		u.InputTokens = max(0, input-d.CachedTokens-d.CacheWriteTokens)
	}
	return u
}

// maxMerge keeps the larger of each counter: Anthropic streams report input on message_start
// and cumulative totals on message_delta; either may be zero.
func maxMerge(a, b Usage) Usage {
	return Usage{InputTokens: max(a.InputTokens, b.InputTokens), OutputTokens: max(a.OutputTokens, b.OutputTokens),
		CacheReadTokens: max(a.CacheReadTokens, b.CacheReadTokens), CacheWriteTokens: max(a.CacheWriteTokens, b.CacheWriteTokens),
		CacheWrite1hTokens: max(a.CacheWrite1hTokens, b.CacheWrite1hTokens), UpstreamMicros: max(a.UpstreamMicros, b.UpstreamMicros)}
}

const (
	maxSSELineBytes  = 16 << 20 // one SSE line (response.completed carries the whole output)
	maxJSONBodyBytes = 32 << 20 // non-stream bodies parsed for usage
)

// UsageMeter reads a model response body incrementally (as it is streamed to the client)
// and extracts token usage. It never fails the response: unparseable input yields zero usage.
type UsageMeter struct {
	format   WireFormat
	stream   bool
	buf      []byte
	overflow bool
	usage    Usage
	done     bool
	text     int64 // bytes of answer in the stream so far
}

// StreamedTokens estimates the answer so far from its text. Providers report the real number only at the end.
func (m *UsageMeter) StreamedTokens() int64 { return (m.text + 2) / 3 }

// answerText is how many bytes of answer an event carries: text, reasoning and tool arguments.
func (m *UsageMeter) answerText(payload []byte) int64 {
	var n int
	switch m.format {
	case WireAnthropicMessages:
		var ev struct {
			Delta struct {
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
				JSON     string `json:"partial_json"`
			} `json:"delta"`
		}
		_ = json.Unmarshal(payload, &ev)
		n = len(ev.Delta.Text) + len(ev.Delta.Thinking) + len(ev.Delta.JSON)
	case WireOpenAIChat:
		var ev struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					Reasoning        string `json:"reasoning"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Function struct {
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		_ = json.Unmarshal(payload, &ev)
		for _, c := range ev.Choices {
			n += len(c.Delta.Content) + max(len(c.Delta.Reasoning), len(c.Delta.ReasoningContent))
			for _, t := range c.Delta.ToolCalls {
				n += len(t.Function.Arguments)
			}
		}
	case WireOpenAIResponses:
		var ev struct {
			Delta string `json:"delta"`
		}
		_ = json.Unmarshal(payload, &ev)
		n = len(ev.Delta)
	}
	return int64(n)
}

// NewUsageMeter returns a meter for format; stream selects SSE parsing (text/event-stream).
func NewUsageMeter(format WireFormat, stream bool) *UsageMeter {
	return &UsageMeter{format: format, stream: stream}
}

// Write consumes the next chunk of the response body.
func (m *UsageMeter) Write(p []byte) (int, error) {
	if m.format == WireOther {
		return len(p), nil
	}
	if !m.stream {
		if !m.overflow {
			if len(m.buf)+len(p) > maxJSONBodyBytes {
				m.overflow, m.buf = true, nil
			} else {
				m.buf = append(m.buf, p...)
			}
		}
		return len(p), nil
	}
	m.buf = append(m.buf, p...)
	for {
		i := bytes.IndexByte(m.buf, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimRight(m.buf[:i], "\r")
		m.onLine(line)
		m.buf = m.buf[i+1:]
	}
	if len(m.buf) > maxSSELineBytes {
		m.buf = nil
	}
	if len(m.buf) == 0 {
		m.buf = nil // release the backing array between events
	}
	return len(p), nil
}

// SoFar is the usage that complete events of a stream have reported. It leaves unfinished input alone, so it may be asked
// between reads. A JSON body reports nothing before Usage.
func (m *UsageMeter) SoFar() Usage { return m.usage }

// Usage ends the measurement: it reads what is left, for a JSON body all of it. Call it once the response is over.
func (m *UsageMeter) Usage() Usage {
	if m.done {
		return m.usage
	}
	if m.stream {
		if len(m.buf) > 0 {
			m.onLine(bytes.TrimRight(m.buf, "\r\n"))
			m.buf = nil
		}
		return m.usage
	}
	m.done = true
	if m.overflow || len(m.buf) == 0 {
		return m.usage
	}
	switch m.format {
	case WireAnthropicMessages:
		var body struct {
			Usage *anthropicUsage `json:"usage"`
		}
		if json.Unmarshal(m.buf, &body) == nil && body.Usage != nil {
			m.usage = body.Usage.usage()
		}
	case WireOpenAIChat:
		var body struct {
			Usage *openAIChatUsage `json:"usage"`
		}
		if json.Unmarshal(m.buf, &body) == nil && body.Usage != nil {
			m.usage = body.Usage.usage()
		}
	case WireOpenAIResponses:
		var body struct {
			Usage *responsesUsage `json:"usage"`
		}
		if json.Unmarshal(m.buf, &body) == nil && body.Usage != nil {
			m.usage = body.Usage.usage()
		}
	}
	m.buf = nil
	return m.usage
}

var usageMarker, deltaMarker = []byte(`"usage"`), []byte(`"delta"`)

func (m *UsageMeter) onLine(line []byte) {
	if !bytes.HasPrefix(line, []byte("data:")) {
		return
	}
	payload := bytes.TrimSpace(line[len("data:"):])
	if len(payload) == 0 || payload[0] != '{' {
		return
	}
	if bytes.Contains(payload, deltaMarker) {
		m.text += m.answerText(payload)
	}
	if !bytes.Contains(payload, usageMarker) {
		return
	}
	switch m.format {
	case WireAnthropicMessages:
		var ev struct {
			Type    string `json:"type"`
			Message *struct {
				Usage *anthropicUsage `json:"usage"`
			} `json:"message"`
			Usage *anthropicUsage `json:"usage"`
		}
		if json.Unmarshal(payload, &ev) != nil {
			return
		}
		if ev.Message != nil && ev.Message.Usage != nil {
			m.usage = maxMerge(m.usage, ev.Message.Usage.usage())
		}
		if ev.Usage != nil {
			m.usage = maxMerge(m.usage, ev.Usage.usage())
		}
	case WireOpenAIChat:
		var ev struct {
			Usage *openAIChatUsage `json:"usage"`
		}
		if json.Unmarshal(payload, &ev) == nil && ev.Usage != nil {
			m.usage = ev.Usage.usage()
		}
	case WireOpenAIResponses:
		var ev struct {
			Response *struct {
				Usage *responsesUsage `json:"usage"`
			} `json:"response"`
		}
		if json.Unmarshal(payload, &ev) == nil && ev.Response != nil && ev.Response.Usage != nil {
			m.usage = ev.Response.Usage.usage()
		}
	}
}

// --- pricing ---

// ModelPrice is a model's list price in USD per token, kept as exact decimals (Magpie's
// /v1/models `pricing` strings). Nil fields are unknown.
type ModelPrice struct {
	Prompt     *big.Rat
	Completion *big.Rat
	CacheRead  *big.Rat
	CacheWrite *big.Rat
}

// ParsePrice parses a per-token USD decimal string ("0.000004"); nil when empty or invalid.
func ParsePrice(s string) *big.Rat {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() < 0 {
		return nil
	}
	return r
}

var microsPerUSD = big.NewRat(1_000_000, 1)

// CostMicros returns the list cost of u at p in integer micro-USD, rounded up. Cache prices
// that are unknown fall back to the prompt price. The listed cache-write price is the
// 5-minute rate; the 1-hour part of cache writes is charged at 2× the prompt price.
func CostMicros(u Usage, p ModelPrice) int64 {
	total := new(big.Rat)
	add := func(tokens int64, price *big.Rat) {
		if tokens <= 0 || price == nil {
			return
		}
		total.Add(total, new(big.Rat).Mul(big.NewRat(tokens, 1), price))
	}
	cacheRead, cacheWrite := p.CacheRead, p.CacheWrite
	if cacheRead == nil {
		cacheRead = p.Prompt
	}
	if cacheWrite == nil {
		cacheWrite = p.Prompt
	}
	add(u.InputTokens, p.Prompt)
	add(u.OutputTokens, p.Completion)
	add(u.CacheReadTokens, cacheRead)
	write1h := min(max(u.CacheWrite1hTokens, 0), max(u.CacheWriteTokens, 0))
	add(u.CacheWriteTokens-write1h, cacheWrite)
	if write1h > 0 && p.Prompt != nil {
		add(write1h, new(big.Rat).Mul(big.NewRat(2, 1), p.Prompt))
	}
	total.Mul(total, microsPerUSD)
	q, r := new(big.Int).QuoRem(total.Num(), total.Denom(), new(big.Int))
	if r.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 1<<63 - 1
	}
	return q.Int64()
}

// priceCatalog caches model prices from an upstream /v1/models (5 minutes by default).
type priceCatalog struct {
	baseURL, key string
	client       *http.Client
	ttl          time.Duration
	now          func() time.Time

	fetchMu sync.Mutex // single-flight refresh

	mu        sync.RWMutex
	prices    map[string]ModelPrice
	fetchedAt time.Time
	failedAt  time.Time
	ok        bool
}

const priceRetryAfterFailure = 30 * time.Second

func (c *priceCatalog) fresh() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := c.now()
	if c.ok && now.Sub(c.fetchedAt) < c.ttl {
		return true
	}
	return !c.failedAt.IsZero() && now.Sub(c.failedAt) < priceRetryAfterFailure
}

// lookup returns the price of model, refreshing the catalog when it is stale.
func (c *priceCatalog) lookup(ctx context.Context, model string) (ModelPrice, bool) {
	if !c.fresh() {
		c.refresh(ctx)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if p, ok := c.prices[model]; ok {
		return p, true
	}
	p, ok := c.prices[strings.TrimPrefix(model, "official/")]
	return p, ok
}

// resolveAlias picks the id a default upstream knows a catalog model by: the catalog id when the
// upstream lists it ("anthropic/claude-opus-5-5", OpenRouter style), else a Magpie routing group
// ("auto/claude-opus-5-5"), else the bare model name. With no listing the catalog id is sent.
func (c *priceCatalog) resolveAlias(ctx context.Context, m provider.OfficialCatalogModel) string {
	if !c.fresh() {
		c.refresh(ctx)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.prices) == 0 {
		return m.ID
	}
	bare := strings.TrimPrefix(m.ID, m.Maker+"/")
	for _, id := range []string{m.ID, "auto/" + bare, bare} {
		if _, ok := c.prices[id]; ok {
			return id
		}
	}
	return m.ID
}

// available reports whether the last /v1/models fetch succeeded (refreshing when stale).
func (c *priceCatalog) available(ctx context.Context) bool {
	if !c.fresh() {
		c.refresh(ctx)
	}
	return c.healthy()
}

func (c *priceCatalog) healthy() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ok && c.failedAt.IsZero()
}

// store replaces the catalog with prices fetched elsewhere (the /v1/models passthrough).
func (c *priceCatalog) store(prices map[string]ModelPrice) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prices, c.fetchedAt, c.ok, c.failedAt = prices, c.now(), true, time.Time{}
}

func (c *priceCatalog) refresh(ctx context.Context) {
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	if c.fresh() {
		return
	}
	prices, err := c.fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.failedAt = c.now()
		return
	}
	c.prices, c.fetchedAt, c.ok, c.failedAt = prices, c.now(), true, time.Time{}
}

func (c *priceCatalog) fetch(ctx context.Context) (map[string]ModelPrice, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL(c.baseURL, "/v1/models"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("upstream /v1/models: status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return ParseModelPrices(raw)
}

// ParseModelPrices reads `pricing` from an OpenAI-style /v1/models list (Magpie shape:
// per-token USD strings prompt, completion, input_cache_read, input_cache_write).
func ParseModelPrices(raw []byte) (map[string]ModelPrice, error) {
	var env struct {
		Data []struct {
			ID      string `json:"id"`
			Pricing *struct {
				Prompt          string `json:"prompt"`
				Completion      string `json:"completion"`
				InputCacheRead  string `json:"input_cache_read"`
				InputCacheWrite string `json:"input_cache_write"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse /v1/models: %w", err)
	}
	out := make(map[string]ModelPrice, len(env.Data))
	for _, m := range env.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" || m.Pricing == nil {
			continue
		}
		out[id] = ModelPrice{
			Prompt:     ParsePrice(m.Pricing.Prompt),
			Completion: ParsePrice(m.Pricing.Completion),
			CacheRead:  ParsePrice(m.Pricing.InputCacheRead),
			CacheWrite: ParsePrice(m.Pricing.InputCacheWrite),
		}
	}
	return out, nil
}
