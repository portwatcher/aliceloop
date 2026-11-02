package win32

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// Exercise the packet boundary, including modifier cleanup, rather than a
// second model script that can only assert the answer it supplied itself.
func TestTextStrokeReleasesModifiersOnFailure(t *testing.T) {
	for _, failure := range []string{"none", "cancel", "focus", "write"} {
		t.Run(failure, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			foreground := true
			var sent []keyboardInput
			shift := keyboardInput{Scan: 0x2a, Flags: keyScanCode}
			letter := keyboardInput{Scan: 0x1e, Flags: keyScanCode}
			k := keyboardController{focus: func() error { return nil }, foreground: func() bool { return foreground }, send: func(key keyboardInput) error {
				sent = append(sent, key)
				if len(sent) == 2 {
					switch failure {
					case "cancel":
						cancel()
					case "focus":
						foreground = false
					case "write":
						return errors.New("short write")
					}
				}
				return nil
			}}
			err := k.typeText(ctx, "A", func(string) ([]textStroke, error) { return []textStroke{{shift, letter}}, nil })
			if (err == nil) != (failure == "none") {
				t.Fatalf("error=%v", err)
			}
			letter.Flags |= keyUp
			shift.Flags |= keyUp
			if len(sent) != 4 || sent[2] != letter || sent[3] != shift {
				t.Fatalf("release sequence: %+v", sent)
			}
		})
	}
	prepared := false
	for _, text := range []string{"", "a\nb", "中文", strings.Repeat("a", 201)} {
		err := (keyboardController{}).typeText(context.Background(), text, func(string) ([]textStroke, error) { prepared = true; return nil, nil })
		if err == nil || prepared {
			t.Fatalf("invalid text reached keyboard: %v", err)
		}
	}
}

type textController struct {
	*sim.Driver
	texts    []string
	started  chan struct{}
	released atomic.Bool
}

func (d *textController) InputText(ctx context.Context, text string) error {
	d.texts = append(d.texts, text)
	if text == "Z" {
		close(d.started)
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}
func (d *textController) releaseControllerText(context.Context) error {
	d.released.Store(true)
	return nil
}

func TestElevatedControllerDeliversExactCaptchaText(t *testing.T) {
	parent, child := net.Pipe()
	driver := &textController{Driver: sim.New(nil, 1), started: make(chan struct{})}
	if err := driver.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveController(context.Background(), child, driver, func() error { return nil }) }()
	remote := &elevatedController{connection: parent}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := remote.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := remote.InputText(ctx, "0aB39Z"); err != nil {
		t.Fatal(err)
	}
	// Send the invalid packet through the privileged boundary as well.
	if _, err := remote.call(ctx, controllerRequest{Operation: "text", Text: "a\nb"}); err == nil {
		t.Fatal("helper accepted control characters")
	}
	held, stop := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() { result <- remote.InputText(held, "Z") }()
	select {
	case <-driver.started:
	case <-ctx.Done():
		t.Fatal("text input did not start")
	}
	stop()
	if err := <-result; !errors.Is(err, context.Canceled) || !driver.released.Load() {
		t.Fatalf("text cancellation acknowledged before release: %v", err)
	}
	if _, _, err := remote.Screencap(ctx); err != nil {
		t.Fatalf("cancellation broke the session: %v", err)
	}
	remote.Close()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("helper did not exit")
	}
	if !reflect.DeepEqual(driver.texts, []string{"0aB39Z", "Z"}) {
		t.Fatalf("text changed across the pipe: %v", driver.texts)
	}
}
