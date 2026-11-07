package win32

import (
	"context"
	"testing"
	"time"
)

func TestAMoveIsManySmallPacketsThatSumToIt(t *testing.T) {
	for _, c := range []struct{ dx, dy, steps int }{
		{0, 0, 1}, {10, 0, 1}, {300, 0, 13}, {0, -700, 30}, {-2500, 250, 80}, {4000, 4000, 80},
	} {
		var sx, sy, packets, waits int
		m := mouseMotion{
			focus: func() error { return nil },
			send: func(dx, dy int) error {
				if packets > 0 && (abs(dx) > (abs(c.dx)+c.steps-1)/c.steps+1 || abs(dy) > (abs(c.dy)+c.steps-1)/c.steps+1) {
					t.Fatalf("%+v: packet %d moved %d,%d", c, packets, dx, dy)
				}
				sx, sy, packets = sx+dx, sy+dy, packets+1
				return nil
			},
			wait: func(context.Context, time.Duration) error { waits++; return nil },
		}
		if err := m.move(context.Background(), c.dx, c.dy); err != nil {
			t.Fatal(err)
		}
		if sx != c.dx || sy != c.dy || packets != c.steps || waits != c.steps-1 {
			t.Fatalf("%+v: sum %d,%d in %d packets, %d waits", c, sx, sy, packets, waits)
		}
	}
}

func TestACancelledMoveStopsBetweenPackets(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	packets := 0
	m := mouseMotion{
		focus: func() error { return nil },
		send:  func(int, int) error { packets++; return nil },
		wait: func(ctx context.Context, d time.Duration) error {
			if packets == 3 {
				cancel()
			}
			return ctx.Err()
		},
	}
	if err := m.move(ctx, 600, 0); err == nil || packets != 3 {
		t.Fatalf("err %v after %d packets", err, packets)
	}
}
