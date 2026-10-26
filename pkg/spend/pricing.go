package spend

import "fmt"

// Request is a conservative upper bound, not an estimate of average usage.
type Request struct {
	Model          string
	Endpoint       string
	InputTokens    int64
	OutputTokens   int64
	WebSearchCalls int64
	// StructuredOutput marks a strict json_schema reply format. The schema
	// travels in the request body, so InputTokens already bounds it; output
	// is still capped by OutputTokens and billed at the output rate.
	StructuredOutput bool
}

type price struct{ input, output, search int64 }

// Pricing uses the published long-context prices plus 10% on 2026-10-26:
// https://developers.openai.com/api/docs/pricing . Cached input is deliberately
// charged at the full uncached rate. Unknown models/endpoints fail closed.
func pricing(r Request) (price, error) {
	var p price
	switch r.Model {
	case "gpt-6-astra":
		p = price{input: 22_000, output: 82_500, search: 11_000_000}
	case "gpt-6-luna":
		p = price{input: 220, output: 825, search: 11_000_000}
	default:
		return p, fmt.Errorf("no conservative spend pricing for model %q", r.Model)
	}
	switch r.Endpoint {
	case "responses", "chat/completions":
	case "decisions":
		if r.Model != "gpt-6-luna" {
			return p, fmt.Errorf("spend pricing supports Decisions only with gpt-6-luna")
		}
		p.output = 0
		if r.OutputTokens != 0 {
			return p, fmt.Errorf("Decisions does not support output tokens")
		}
	default:
		return p, fmt.Errorf("no conservative spend pricing for endpoint %q", r.Endpoint)
	}
	if r.StructuredOutput && r.Endpoint == "decisions" {
		return p, fmt.Errorf("structured output pricing requires Responses or Chat Completions")
	}
	if r.WebSearchCalls != 0 && r.Endpoint != "responses" {
		return p, fmt.Errorf("search pricing requires Responses")
	}
	return p, nil
}

func (p price) cost(input, output, search int64) (int64, error) {
	if input < 0 || input > 100_000_000 || output < 0 || output > 1_000_000 || search < 0 || search > 100 {
		return 0, fmt.Errorf("spend token/search bounds are invalid")
	}
	return input*p.input + output*p.output + search*p.search, nil
}
