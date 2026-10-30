package harness

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A connect the backend abandoned in native code is a refused find_window
// at once: retrying until timeout_s would only meet the busy backend.
func TestFindWindowRefusesAnAbandonedConnect(t *testing.T) {
	for _, cause := range []error{ErrBackendTimeout, ErrBackendBusy} {
		f := newFixture(t, nil)
		b := f.open(DefaultCaps(), 50, "", "responses")
		f.fake.connectErr = fmt.Errorf("%w: connecting to \"sim\"", cause)
		title := "sim"
		start := time.Now()
		c := call(t, b, "find_window", FindWindowArgs{Title: &title, TimeoutS: 30})
		if !c.Refused || !strings.Contains(c.Result, cause.Error()) || f.fake.connects != 1 || time.Since(start) > 5*time.Second {
			t.Fatalf("%v: %d connects in %s: %s", cause, f.fake.connects, time.Since(start), c.Result)
		}
		if b.S.Window != "" {
			t.Fatalf("window %q recorded", b.S.Window)
		}
	}
}
