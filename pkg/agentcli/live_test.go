package agentcli

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveAgentTurn runs one real turn through an installed agent and its
// login, so the CLI flags and the reply parsing are checked against the
// real program. It is off unless ALICELOOP_LIVE_AGENT names the agent
// (claude_code or codex); ALICELOOP_LIVE_AGENT_PATH may name the CLI and
// ALICELOOP_LIVE_AGENT_MODEL the model. It uses the plan's quota once.
func TestLiveAgentTurn(t *testing.T) {
	kind := Kind(os.Getenv("ALICELOOP_LIVE_AGENT"))
	if kind == "" {
		t.Skip("set ALICELOOP_LIVE_AGENT=claude_code or codex to run one real turn")
	}
	a := Agent{Kind: kind, Path: os.Getenv("ALICELOOP_LIVE_AGENT_PATH"), Model: os.Getenv("ALICELOOP_LIVE_AGENT_MODEL"), Dir: t.TempDir(), Timeout: 3 * time.Minute}
	st := Detect(context.Background(), kind, a.Path)
	t.Logf("detect: %+v", st)
	if st.Error != "" {
		t.Fatal(st.Error)
	}
	req := request()
	req.Messages[len(req.Messages)-1].Text = "Images from round 1 (a 1x1 test image). Now call noop with n set to 7 and say OK."
	start := time.Now()
	reply, err := a.Turn(context.Background(), req)
	t.Logf("after %s: text %q calls %+v usage %+v err %v", time.Since(start).Round(time.Millisecond), reply.Text, reply.Calls, reply.Usage, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Calls) != 1 || reply.Calls[0].Name != "noop" {
		t.Fatalf("expected one noop call: %+v", reply)
	}
}
