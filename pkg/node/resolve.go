package node

import "fmt"

// ResolveParams is AliceResolve: hand a recognized blocker to the session's
// resolver chain (pkg/resolver). The node succeeds when a resolver resolved
// it, so a [JumpBack] handler returns to the interrupted node; otherwise it
// fails and on_error runs. Typical placement is a [JumpBack] entry whose
// recognition is AliceScreen expecting the blocker screen (or "unknown").
//
//	{"kind": "captcha", "reason": "slider verification"}
type ResolveParams struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason,omitempty"`
}

func (p ResolveParams) Validate() error {
	if !validName(p.Kind) {
		return fmt.Errorf("%s needs a blocker kind", Resolve)
	}
	return nil
}
