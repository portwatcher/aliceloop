package update

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Token is the GitHub token for the release API: GH_TOKEN, then
// GITHUB_TOKEN, then the one a signed-in gh CLI holds, else "". A public
// repository needs none; a private one's releases answer 404 without it.
// The token is sent to the API host alone.
func Token(ctx context.Context) string {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if t := strings.TrimSpace(os.Getenv(name)); t != "" {
			return t
		}
	}
	gh, err := exec.LookPath("gh")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gh, "auth", "token", "--hostname", "github.com")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
