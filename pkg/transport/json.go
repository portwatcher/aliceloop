// Package transport provides bounded, context-aware JSON HTTP requests.
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func Post(ctx context.Context, client *http.Client, url, key string, in, out any) error {
	return PostWithHeaders(ctx, client, url, key, nil, in, out)
}

// PostWithHeaders is Post with extra request headers (a service's opt-in
// flag such as TypeSafe-Danger-Zone-Images). Content-Type and the bearer
// key are set here and cannot be overridden.
func PostWithHeaders(ctx context.Context, client *http.Client, url, key string, headers map[string]string, in, out any) error {
	b, e := json.Marshal(in)
	if e != nil {
		return e
	}
	b, e = guardServiceTier(ctx, url, b)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if e != nil {
		return e
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	ticket, e := reserveRequest(ctx, url, b)
	if e != nil {
		return e
	}
	// Redirects can resend a paid request without a second reservation. Disable
	// them on a shallow client copy so callers' shared clients stay unchanged.
	if ticket != nil {
		guarded := *client
		guarded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &guarded
	}
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseError(resp)
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if e != nil {
		return e
	}
	if len(data) > 4<<20 {
		return fmt.Errorf("API response too large")
	}
	if e = settleResponse(ticket, data); e != nil {
		return e
	}
	return json.Unmarshal(data, out)
}
func ChatURL(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}
