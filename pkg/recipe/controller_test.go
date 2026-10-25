package recipe

import "testing"

func TestControllerURLIsExplicitLocalWindowsOnly(t *testing.T) {
	for _, u := range []string{"https://127.0.0.1:7793", "http://example.com", "http://127.0.0.1/a", "http://u:p@127.0.0.1", "http://127.0.0.1?token=a", "http://0.0.0.0"} {
		if err := (Target{ControllerURL: u, Platform: "windows", Driver: "auto"}).validateControllerURL(); err == nil {
			t.Fatalf("accepted %s", u)
		}
	}
	for _, u := range []string{"http://127.0.0.1:7793", "http://[::1]:7793/"} {
		if err := (Target{ControllerURL: u, Platform: "windows", Driver: "auto"}).validateControllerURL(); err != nil {
			t.Fatal(err)
		}
	}
}
