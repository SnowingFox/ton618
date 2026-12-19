package officialgw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
)

// HTTPLedger calls galaxia-server's /internal/gateway/* endpoints with the service token.
type HTTPLedger struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

func (l *HTTPLedger) post(ctx context.Context, path string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(l.BaseURL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.Token)
	c := l.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %d %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

func (l *HTTPLedger) Reserve(ctx context.Context, r gatewayapi.ReserveRequest) (gatewayapi.ReserveResponse, error) {
	var out gatewayapi.ReserveResponse
	return out, l.post(ctx, "/internal/gateway/reserve", r, &out)
}

func (l *HTTPLedger) Extend(ctx context.Context, r gatewayapi.ExtendRequest) (gatewayapi.ExtendResponse, error) {
	var out gatewayapi.ExtendResponse
	return out, l.post(ctx, "/internal/gateway/extend", r, &out)
}

func (l *HTTPLedger) Report(ctx context.Context, u gatewayapi.UsageReport) (gatewayapi.UsageResponse, error) {
	var out gatewayapi.UsageResponse
	return out, l.post(ctx, "/internal/gateway/usage", u, &out)
}
