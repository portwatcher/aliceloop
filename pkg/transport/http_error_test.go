package transport

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/spend"
)

func TestHTTPErrorOnlyReportsAllowlistedMachineFields(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"quota", `{"error":{"code":"insufficient_quota","type":"insufficient_quota","message":"secret message","param":"secret param"},"secret":"secret value"}`, "API returned HTTP 429 (code=insufficient_quota; type=insufficient_quota)"},
		{"rate", `{"error":{"code":"rate_limit_exceeded","type":"tokens"}}`, "API returned HTTP 429 (code=rate_limit_exceeded; type=tokens)"},
		{"unknown", `{"error":{"code":"secret_token","type":"secret_type","message":"secret"}}`, "API returned HTTP 429"},
		{"suffix", `{"error":{"code":"insufficient_quota_secret","type":"tokens_secret"}}`, "API returned HTTP 429"},
		{"injection", `{"error":{"code":"rate_limit_exceeded\r\nsecret","type":"tokens\nsecret"}}`, "API returned HTTP 429"},
		{"long", `{"error":{"code":"` + strings.Repeat("secret", 100) + `","type":"` + strings.Repeat("secret", 100) + `"}}`, "API returned HTTP 429"},
		{"mixed", `{"error":{"code":"secret","type":"requests"}}`, "API returned HTTP 429 (type=requests)"},
		{"wrong type", `{"error":{"code":123,"type":"tokens"}}`, "API returned HTTP 429"},
		{"null", `{"error":null}`, "API returned HTTP 429"},
		{"malformed", `{"error":{"code":"insufficient_quota"`, "API returned HTTP 429"},
		{"html", "<html>secret</html>", "API returned HTTP 429"},
		{"trailing", `{"error":{"code":"insufficient_quota"}}secret`, "API returned HTTP 429"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &http.Response{StatusCode: 429, Header: http.Header{"X-Secret": {"header-secret"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			if got := responseError(response).Error(); got != tc.want {
				t.Fatalf("diagnostic %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHTTPErrorRetryAfterIsOneBoundedDecimal(t *testing.T) {
	for _, tc := range []struct {
		values []string
		want   string
	}{
		{nil, ""}, {[]string{"0"}, "0"}, {[]string{"60"}, "60"}, {[]string{"00060"}, "60"}, {[]string{"86400"}, "86400"},
		{[]string{""}, ""}, {[]string{"86401"}, ""}, {[]string{"9999999999999999999999999999999"}, ""},
		{[]string{"+1"}, ""}, {[]string{"-1"}, ""}, {[]string{"1.5"}, ""}, {[]string{"1e2"}, ""},
		{[]string{" 1"}, ""}, {[]string{"1 "}, ""}, {[]string{"1\r\nsecret"}, ""}, {[]string{"１"}, ""},
		{[]string{"Mon, 26 Oct 2026 00:00:00 GMT"}, ""}, {[]string{"1, 2"}, ""}, {[]string{"1", "1"}, ""},
	} {
		t.Run(fmt.Sprint(tc.values), func(t *testing.T) {
			response := &http.Response{StatusCode: 503, Header: http.Header{"Retry-After": tc.values}, Body: io.NopCloser(strings.NewReader("secret"))}
			want := "API returned HTTP 503"
			if tc.want != "" {
				want += " (retry_after_seconds=" + tc.want + ")"
			}
			if got := responseError(response).Error(); got != want {
				t.Fatalf("diagnostic %q, want %q", got, want)
			}
		})
	}
}

type countErrorBody struct{ bytesRead int }

func (r *countErrorBody) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 's'
	}
	r.bytesRead += len(p)
	return len(p), nil
}

func TestHTTPErrorBodyReadIsBoundedAndOversizeDiscardsMetadata(t *testing.T) {
	r := &countErrorBody{}
	response := &http.Response{StatusCode: 502, Header: http.Header{"Retry-After": {"12"}}, Body: io.NopCloser(r)}
	if got := responseError(response).Error(); got != "API returned HTTP 502 (retry_after_seconds=12)" || r.bytesRead != maxErrorBodyBytes+1 {
		t.Fatalf("diagnostic %q, read %d bytes", got, r.bytesRead)
	}
	for _, size := range []int{maxErrorBodyBytes, maxErrorBodyBytes + 1} {
		prefix := `{"error":{"code":"insufficient_quota"},"message":"`
		body := prefix + strings.Repeat("x", size-len(prefix)-2) + `"}`
		response.Body = io.NopCloser(strings.NewReader(body))
		got := responseError(response).Error()
		if strings.Contains(got, "code=") != (size == maxErrorBodyBytes) {
			t.Fatalf("size %d produced %q", size, got)
		}
	}
}

func TestHTTPErrorRetainsReservationAndNeverRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.json")
	guard, err := spend.Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	reserved := make(chan float64, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		snapshot, e := guard.Snapshot(r.Context())
		if e != nil || snapshot.Pending != 1 || snapshot.Requests != 1 {
			t.Errorf("pre-response reservation: %+v, %v", snapshot, e)
		}
		reserved <- snapshot.ChargedUSD
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"code":"insufficient_quota","type":"insufficient_quota","message":"secret server message"},"usage":{"input_tokens":0,"output_tokens":0}}`)
	}))
	defer server.Close()
	var out any
	err = Post(WithSpendGuard(context.Background(), guard), server.Client(), server.URL+"/responses", "secret-api-key", map[string]any{"model": "gpt-6-luna", "input": "secret prompt", "max_output_tokens": 64}, &out)
	want := "API returned HTTP 429 (code=insufficient_quota; type=insufficient_quota; retry_after_seconds=60)"
	if err == nil || err.Error() != want || calls.Load() != 1 || out != nil {
		t.Fatalf("error=%v calls=%d out=%v", err, calls.Load(), out)
	}
	chargedBeforeResponse := <-reserved
	reopened, err := spend.Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := reopened.Snapshot(context.Background())
	if err != nil || snapshot.Pending != 1 || snapshot.Requests != 1 || snapshot.ChargedUSD != chargedBeforeResponse || snapshot.ChargedUSD <= 0 {
		t.Fatalf("HTTP failure changed reserved charge: %+v before=%g err=%v", snapshot, chargedBeforeResponse, err)
	}
}

func TestHTTPErrorBodyCancellationPreservesStatusAndReservation(t *testing.T) {
	ctx, guard := guardedContext(t, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"code":"rate_limit_exceeded"`) // incomplete body must not be logged
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client := server.Client()
	client.Transport = cancelBodyTransport{base: client.Transport, cancel: cancel}
	var out any
	err := Post(ctx, client, server.URL+"/responses", "", map[string]any{"model": "gpt-6-luna", "max_output_tokens": 64}, &out)
	if err == nil || err.Error() != "API returned HTTP 429" || calls.Load() != 1 {
		t.Fatalf("error=%v calls=%d", err, calls.Load())
	}
	snapshot, err := guard.Snapshot(context.Background())
	if err != nil || snapshot.Pending != 1 || snapshot.Requests != 1 || snapshot.ChargedUSD <= 0 {
		t.Fatalf("cancel changed reservation: %+v, %v", snapshot, err)
	}
}

type cancelBodyTransport struct {
	base   http.RoundTripper
	cancel context.CancelFunc
}

func (t cancelBodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err == nil {
		t.cancel()
	}
	return resp, err
}
