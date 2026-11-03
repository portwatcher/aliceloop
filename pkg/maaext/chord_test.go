package maaext

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
)

type chordDriver struct {
	*toggleDriver
	holdErr    error
	downErr    error
	cancel     context.CancelFunc
	releaseErr error
}

func (d *chordDriver) KeyDown(ctx context.Context, key string) error {
	d.toggleDriver.KeyDown(ctx, key)
	if d.cancel != nil {
		d.cancel()
	}
	return d.downErr
}

func (d *chordDriver) KeyHold(ctx context.Context, key string, ms int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.log = append(d.log, fmt.Sprintf("hold %s %d", key, ms))
	return d.holdErr
}

func (d *chordDriver) KeyUp(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("release received cancelled context: %w", err)
	}
	d.toggleDriver.KeyUp(ctx, key)
	return d.releaseErr
}

func TestChordReleasesOnSuccessCancellationAndPartialFailure(t *testing.T) {
	failure := errors.New("device write uncertain")
	for _, test := range []struct {
		name       string
		down, hold error
		cancel     bool
		want       []string
	}{
		{"success", nil, nil, false, []string{"down ALT", "hold 1 80", "up ALT"}},
		{"partial modifier", failure, nil, false, []string{"down ALT", "up ALT"}},
		{"final key failure", nil, failure, false, []string{"down ALT", "hold 1 80", "up 1", "up ALT"}},
		{"cancel after modifier", nil, nil, true, []string{"down ALT", "up 1", "up ALT"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &chordDriver{toggleDriver: &toggleDriver{newMacroDriver()}, downErr: test.down, holdErr: test.hold}
			if test.cancel {
				d.cancel = cancel
			}
			err := holdDriverChord(ctx, d, d, []string{"ALT", "1"}, 80)
			if !reflect.DeepEqual(d.log, test.want) {
				t.Fatalf("events %v, want %v", d.log, test.want)
			}
			if test.name == "success" && err != nil {
				t.Fatal(err)
			}
			if test.cancel && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation lost: %v", err)
			}
			if (test.down != nil || test.hold != nil) && !errors.Is(err, failure) {
				t.Fatalf("write failure lost: %v", err)
			}
		})
	}
	// A failed release is reported and does not prevent releasing other keys.
	d := &chordDriver{toggleDriver: &toggleDriver{newMacroDriver()}, holdErr: failure, releaseErr: failure}
	if err := holdDriverChord(context.Background(), d, d, []string{"CTRL", "ALT", "1"}, 40); !errors.Is(err, failure) || len(d.log) != 6 {
		t.Fatalf("release failure: %v %v", d.log, err)
	}
}

func TestControllerValidatesWholeChordBeforeInput(t *testing.T) {
	d := &toggleDriver{newMacroDriver()}
	c := &DriverController{Driver: d, Ctx: context.Background()}
	if !c.Connect() {
		t.Fatal(c.LastError())
	}
	key := 70
	if err := c.Macro(nil, []node.MacroStep{{Key: &key}, {Chord: []int{18, 9999}}}); err == nil || len(d.log) != 0 {
		t.Fatalf("unknown later key sent input: %v %v", d.log, err)
	}
	if err := c.Macro(nil, []node.MacroStep{{Chord: []int{18, 49}, HoldMS: 80}}); err != nil || !reflect.DeepEqual(d.log, []string{"down ALT", "hold 1 80", "up ALT"}) {
		t.Fatalf("mapped chord: %v %v", d.log, err)
	}
	plain := newMacroDriver()
	pc := &DriverController{Driver: plain, Ctx: context.Background()}
	if !pc.Connect() {
		t.Fatal(pc.LastError())
	}
	if err := pc.Macro(nil, []node.MacroStep{{Key: &key}, {Chord: []int{18, 49}}}); err == nil || len(plain.log) != 0 {
		t.Fatalf("missing toggle sent partial macro: %v %v", plain.log, err)
	}
}

type chordPoster struct {
	log    []int
	fail   int
	cancel context.CancelFunc
}

func (p *chordPoster) keyDown(k int) error {
	p.log = append(p.log, k)
	if p.cancel != nil {
		p.cancel()
	}
	if k == p.fail {
		return errors.New("down failed")
	}
	return nil
}
func (p *chordPoster) keyUp(k int) error      { p.log = append(p.log, -k); return nil }
func (p *chordPoster) moveRel(int, int) error { return nil }

func TestMaaPostedChordReleasesInReverse(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		p := &chordPoster{}
		if cancelEarly {
			p.cancel = cancel
		}
		err := runMacroSteps(ctx, p, []node.MacroStep{{Chord: []int{18, 49}, HoldMS: 1}})
		cancel()
		want := []int{18, 49, -49, -18}
		if cancelEarly {
			want = []int{18, -18}
		}
		if !reflect.DeepEqual(p.log, want) || (cancelEarly && !errors.Is(err, context.Canceled)) || (!cancelEarly && err != nil) {
			t.Fatalf("posted chord %v: %v %v", cancelEarly, p.log, err)
		}
	}
	p := &chordPoster{fail: 49}
	if err := holdPostedChord(context.Background(), p, []int{18, 49}, 1); err == nil || !reflect.DeepEqual(p.log, []int{18, 49, -49, -18}) {
		t.Fatalf("uncertain post not released: %v %v", p.log, err)
	}
}
