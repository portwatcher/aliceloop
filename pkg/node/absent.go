package node

import "fmt"

// Absent is AliceAbsent: a recognition that hits when the named recognition
// node misses on the frame being judged. Maa's own `inverse` is a field of
// the pipeline node, which `Context.RunRecognition` and the sub-nodes of an
// And/Or ignore (design §8.8), so a negated condition could not be combined
// with others; this node can sit anywhere a recognition can, including the
// members of an And/Or and a manifest's skip_when.
const Absent = "AliceAbsent"

// AbsentParams names the node that must miss.
//
//	{"node": "Read.AutoExit"}
type AbsentParams struct {
	Node string `json:"node"`
}

func (p AbsentParams) Validate() error {
	if p.Node == "" {
		return fmt.Errorf("%s needs a node", Absent)
	}
	return nil
}

// Hit observes the node on the frame and reports whether it missed. An
// observation error is not an absence: it is returned, and the caller
// misses with the error in its evidence.
func (p AbsentParams) Hit(o Observer) (bool, Observation, error) {
	if err := p.Validate(); err != nil {
		return false, Observation{}, err
	}
	obs, err := o.Observe(p.Node)
	if err != nil {
		return false, obs, err
	}
	return !obs.Hit, obs, nil
}
