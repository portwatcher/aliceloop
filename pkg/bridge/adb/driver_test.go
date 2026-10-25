package adb

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The subprocess stands in for the external CLI, recording the actual argv contract.
func TestMain(m *testing.M) {
	if log := os.Getenv("ALICELOOP_TEST_ADB_LOG"); log != "" {
		args := os.Args[1:]
		f, e := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			os.Exit(2)
		}
		json.NewEncoder(f).Encode(args)
		f.Close()
		if len(args) >= 2 && args[0] == "-s" {
			args = args[2:]
		}
		switch strings.Join(args, " ") {
		case "get-state":
			fmt.Println("device")
		case "shell input":
			fmt.Println("keyevent [--duration <duration to hold key down in ms>]")
		case "exec-out screencap -p":
			img := image.NewRGBA(image.Rect(0, 0, 4, 3))
			img.Set(1, 1, color.RGBA{R: 255, A: 255})
			png.Encode(os.Stdout, img)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func TestADBDeviceAndInputProtocol(t *testing.T) {
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "calls.jsonl")
	t.Setenv("ALICELOOP_TEST_ADB_LOG", path)
	d := &Driver{Path: binary, Serial: "127.0.0.1:5555"}
	ctx := context.Background()
	if e = d.Connect(ctx); e != nil {
		t.Fatal(e)
	}
	img, _, e := d.Screencap(ctx)
	if e != nil || img.Bounds() != image.Rect(0, 0, 4, 3) {
		t.Fatalf("capture=%v %v", img, e)
	}
	if e = d.Tap(ctx, 12, 34); e != nil {
		t.Fatal(e)
	}
	if e = d.Swipe(ctx, 1, 2, 3, 4, 500); e != nil {
		t.Fatal(e)
	}
	if e = d.KeyHold(ctx, "W", 400); e != nil {
		t.Fatal(e)
	}
	if e = d.InputText(ctx, "hello 'world'"); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var args []string
		if e = json.Unmarshal([]byte(line), &args); e != nil {
			t.Fatal(e)
		}
		calls = append(calls, args)
	}
	want := [][]string{{"connect", "127.0.0.1:5555"}, {"-s", "127.0.0.1:5555", "get-state"}, {"-s", "127.0.0.1:5555", "exec-out", "screencap", "-p"}, {"-s", "127.0.0.1:5555", "shell", "input", "tap", "12", "34"}, {"-s", "127.0.0.1:5555", "shell", "input", "swipe", "1", "2", "3", "4", "500"}, {"-s", "127.0.0.1:5555", "shell", "input"}, {"-s", "127.0.0.1:5555", "shell", "input", "keyevent", "--duration", "400", "51"}, {"-s", "127.0.0.1:5555", "shell", "input", "text", "'hello%s'\\''world'\\'''"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("ADB protocol mismatch\ngot %q\nwant %q", calls, want)
	}
}

func TestWheelBecomesSwipeFromPosition(t *testing.T) {
	for _, tc := range []struct {
		notches  int
		at       image.Point
		to       image.Point
		duration int
	}{
		{2, image.Pt(500, 800), image.Pt(500, 560), 600},
		{-1, image.Pt(500, 800), image.Pt(500, 920), 300},
		{3, image.Pt(40, 100), image.Pt(40, 0), 900},
	} {
		from, to, ms, err := WheelSwipe(&tc.at, tc.notches)
		if err != nil || from != tc.at || to != tc.to || ms != tc.duration {
			t.Fatalf("%d notches: %v→%v %dms %v", tc.notches, from, to, ms, err)
		}
	}
	if _, _, _, err := WheelSwipe(nil, 1); err == nil || !strings.Contains(err.Error(), "needs x and y") {
		t.Fatalf("cursor wheel on a touch screen: %v", err)
	}
	if _, _, _, err := WheelSwipe(&image.Point{}, 0); err == nil {
		t.Fatal("zero notches accepted")
	}
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "calls.jsonl")
	t.Setenv("ALICELOOP_TEST_ADB_LOG", path)
	d := &Driver{Path: binary, Serial: "emulator-5554"}
	if e = d.Wheel(context.Background(), &image.Point{X: 500, Y: 800}, 1); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var args []string
	if e = json.Unmarshal(b, &args); e != nil {
		t.Fatal(e)
	}
	if want := []string{"-s", "emulator-5554", "shell", "input", "swipe", "500", "800", "500", "680", "300"}; !reflect.DeepEqual(args, want) {
		t.Fatalf("wheel swipe=%q want %q", args, want)
	}
}
