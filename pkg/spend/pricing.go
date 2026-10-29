package spend

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"strings"
)

// Request is a conservative upper bound, not an estimate of average usage.
type Request struct {
	Model    string
	Endpoint string
	// Origin is the API's scheme://host[:port] (see Origin). The built-in
	// prices hold only at https://api.openai.com and loopback services; ""
	// is a caller in this module that sends nothing over the network.
	Origin         string
	InputTokens    int64
	OutputTokens   int64
	WebSearchCalls int64
	// StructuredOutput marks a strict json_schema reply format. The schema
	// travels in the request body, so InputTokens already bounds it; output
	// is still capped by OutputTokens and billed at the output rate.
	StructuredOutput bool
}

// Rate is the operator's price for one model at one API origin: the
// pricing settings of the configured endpoint. It admits a model the
// built-in table does not know, or a gateway the table does not cover.
type Rate struct {
	Model         string
	Origin        string
	InputUSDPerM  float64
	OutputUSDPerM float64
}

func (r Rate) validate() error {
	if r.Model == "" || r.Origin == "" {
		return fmt.Errorf("a configured spend price needs a model and an API origin")
	}
	for _, v := range []float64{r.InputUSDPerM, r.OutputUSDPerM} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 10000 {
			return fmt.Errorf("a configured spend price must be in (0, 10000] USD per million tokens")
		}
	}
	return nil
}

// price is nano-dollars per token (input, output) and per search call.
type price struct{ input, output, search int64 }

// margin is the conservative markup on every price, built-in or configured.
const margin = 1.1

// builtin uses the published long-context prices plus 10% on 2026-10-26:
// https://developers.openai.com/api/docs/pricing . Cached input is
// deliberately charged at the full uncached rate.
var builtin = map[string]price{
	"gpt-6-astra": {input: 22_000, output: 82_500, search: 11_000_000},
	"gpt-6-luna":  {input: 220, output: 825, search: 11_000_000},
}

// Builtin reports whether model has a built-in price.
func Builtin(model string) bool {
	_, ok := builtin[model]
	return ok
}

// Origin normalizes an API URL to scheme://host[:port], dropping the
// scheme's default port, as Rate and Request compare it.
func Origin(u *url.URL) string {
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// builtinOrigin is where the built-in prices hold: OpenAI's own API, and
// loopback for local compatible services and offline fixtures. A remote
// gateway with a familiar model name need not use OpenAI's prices.
func builtinOrigin(origin string) bool {
	if origin == "" || origin == "https://api.openai.com" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}

// perToken is a configured USD-per-million price as nano-dollars per token
// with the margin, rounded up; float noise below a millionth of a
// nano-dollar is dropped first, so $1.50 becomes 1650, not 1651.
func perToken(usdPerM float64) int64 {
	return int64(math.Ceil(math.Round(usdPerM*1000*margin*1e6) / 1e6))
}

// pricing fails closed: a model is priced by the built-in table at its
// origins, or by a configured Rate for exactly that model and origin; when
// both apply, each component takes the higher price.
func pricing(r Request, rates []Rate) (price, error) {
	p, known := builtin[r.Model]
	known = known && builtinOrigin(r.Origin)
	var custom *price
	for _, rate := range rates {
		if rate.Model == r.Model && rate.Origin == r.Origin {
			custom = &price{input: perToken(rate.InputUSDPerM), output: perToken(rate.OutputUSDPerM)}
			break
		}
	}
	switch {
	case known && custom != nil:
		p.input, p.output = max(p.input, custom.input), max(p.output, custom.output)
	case custom != nil:
		p = *custom
	case !known:
		where := ""
		if r.Origin != "" {
			where = " at " + r.Origin
		}
		return p, fmt.Errorf("no conservative spend pricing for model %q%s: set pricing.input_usd_per_m and pricing.output_usd_per_m (ALICELOOP_PRICE_INPUT_USD_PER_M, ALICELOOP_PRICE_OUTPUT_USD_PER_M) for it", r.Model, where)
	}
	switch r.Endpoint {
	case "responses", "chat/completions":
	case "decisions":
		if r.Model != "gpt-6-luna" || !known {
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
	if r.WebSearchCalls != 0 && p.search == 0 {
		return p, fmt.Errorf("search pricing is known only for built-in models at their origins")
	}
	return p, nil
}

// Quote is the guard's per-million-token price, margin included, for a
// Responses or Chat Completions request to model at origin, or why the
// guard would refuse it. The console and doctor show it before a request.
func Quote(model, origin string, rates []Rate) (inputUSDPerM, outputUSDPerM float64, err error) {
	for _, r := range rates {
		if err := r.validate(); err != nil {
			return 0, 0, err
		}
	}
	p, err := pricing(Request{Model: model, Origin: origin, Endpoint: "responses"}, rates)
	if err != nil {
		return 0, 0, err
	}
	return float64(p.input) / 1000, float64(p.output) / 1000, nil
}

func (p price) cost(input, output, search int64) (int64, error) {
	if input < 0 || input > 100_000_000 || output < 0 || output > 1_000_000 || search < 0 || search > 100 {
		return 0, fmt.Errorf("spend token/search bounds are invalid")
	}
	return input*p.input + output*p.output + search*p.search, nil
}
