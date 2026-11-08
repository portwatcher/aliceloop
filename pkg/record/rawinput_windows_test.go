//go:build windows

package record

import "testing"

// Raw input registers on its own window thread and unregisters; a second
// listener waits for the first to stop.
func TestListenRegistersAndStops(t *testing.T) {
	for i := 0; i < 2; i++ {
		stop, err := listen(func(Input) {})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := listen(func(Input) {}); err == nil {
			t.Fatal("two listeners at once")
		}
		stop()
		stop() // twice is fine
	}
}
