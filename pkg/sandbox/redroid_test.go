package sandbox

import (
	"context"
	"testing"
)

func TestSandboxSpecValidationAndDefaults(t *testing.T) {
	var s Spec
	s.Defaults("/tmp/.aliceloop/runtime")
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Serial() != "127.0.0.1:5555" || s.Brand != "samsung" || s.Width != 1920 || s.Height != 1080 {
		t.Fatalf("unexpected defaults: %+v", s)
	}
	for _, bad := range []Spec{
		{Name: "../bad", Image: s.Image, Port: 5555, Width: 1920, Height: 1080, DPI: 320, Brand: "samsung", Model: "SM"},
		{Name: "ok", Image: "--privileged", Port: 5555, Width: 1920, Height: 1080, DPI: 320, Brand: "samsung", Model: "SM"},
		{Name: "ok", Image: s.Image, Port: 70000, Width: 1920, Height: 1080, DPI: 320, Brand: "samsung", Model: "SM"},
		{Name: "ok", Image: s.Image, Port: 5555, Width: 100, Height: 1080, DPI: 320, Brand: "samsung", Model: "SM"},
		{Name: "ok", Image: s.Image, Port: 5555, Width: 1920, Height: 1080, DPI: 320, Brand: "bad brand", Model: "SM"},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("accepted invalid sandbox spec: %+v", bad)
		}
	}
	s.DockerPath = "nonexistent-docker-binary-for-test"
	st, err := s.Inspect(context.Background())
	if err != nil || st.Running || st.Detail != "docker CLI not installed" {
		t.Fatalf("inspect=%+v err=%v", st, err)
	}
}
