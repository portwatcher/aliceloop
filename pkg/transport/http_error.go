package transport

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const maxErrorBodyBytes = 16 << 10

// responseError intentionally discards messages, arbitrary identifiers and raw
// bodies. Even a syntactically valid code could contain a credential or prompt;
// only these fixed machine values are permitted in diagnostics.
func responseError(resp *http.Response) error {
	var fields []string
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes+1))
	if err == nil && len(data) <= maxErrorBodyBytes {
		var body struct {
			Error struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &body) == nil {
			if safeErrorCode(body.Error.Code) {
				fields = append(fields, "code="+body.Error.Code)
			}
			if safeErrorType(body.Error.Type) {
				fields = append(fields, "type="+body.Error.Type)
			}
		}
	}
	if seconds, ok := retryAfterSeconds(resp.Header.Values("Retry-After")); ok {
		fields = append(fields, "retry_after_seconds="+strconv.Itoa(seconds))
	}
	if len(fields) == 0 {
		return fmt.Errorf("API returned HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("API returned HTTP %d (%s)", resp.StatusCode, strings.Join(fields, "; "))
}

func safeErrorCode(value string) bool {
	switch value {
	case "rate_limit_exceeded", "insufficient_quota", "invalid_api_key",
		"billing_hard_limit_reached", "billing_not_active", "account_deactivated",
		"context_length_exceeded", "model_not_found", "invalid_request_error",
		"permission_denied", "server_error", "temporarily_unavailable":
		return true
	}
	return false
}

func safeErrorType(value string) bool {
	switch value {
	case "rate_limit_error", "requests", "tokens", "insufficient_quota",
		"invalid_request_error", "authentication_error", "permission_error",
		"server_error", "api_error":
		return true
	}
	return false
}

// This is diagnostic information, never a retry instruction. HTTP dates,
// duplicate values and intervals beyond one day are deliberately omitted.
func retryAfterSeconds(values []string) (int, bool) {
	if len(values) != 1 || len(values[0]) == 0 || len(values[0]) > 5 {
		return 0, false
	}
	for _, r := range values[0] {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(values[0])
	return n, err == nil && n <= 86400
}
