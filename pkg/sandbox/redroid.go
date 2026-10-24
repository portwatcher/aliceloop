// Package sandbox manages containerized Android (Redroid) targets via the Docker CLI.
package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var validNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

type Spec struct {
	DockerPath string
	ADBPath    string
	Name       string
	Image      string
	Port       int
	Width      int
	Height     int
	DPI        int
	DataDir    string
	Brand      string
	Model      string
}

type Status struct {
	Running bool   `json:"running"`
	Name    string `json:"name"`
	Serial  string `json:"serial"`
	Image   string `json:"image"`
	Detail  string `json:"detail"`
}

func (s *Spec) Defaults(runtimeDir string) {
	if s.DockerPath == "" {
		s.DockerPath = "docker"
	}
	if s.ADBPath == "" {
		s.ADBPath = "adb"
	}
	if s.Name == "" {
		s.Name = "aliceloop-redroid"
	}
	if s.Image == "" {
		s.Image = "redroid/redroid:14.0.0_64only-latest"
	}
	if s.Port == 0 {
		s.Port = 5555
	}
	if s.Width == 0 {
		s.Width = 1920
	}
	if s.Height == 0 {
		s.Height = 1080
	}
	if s.DPI == 0 {
		s.DPI = 320
	}
	if s.DataDir == "" && runtimeDir != "" {
		s.DataDir = filepath.Join(filepath.Dir(runtimeDir), "sandbox", s.Name)
	}
	if s.Brand == "" {
		s.Brand = "samsung"
	}
	if s.Model == "" {
		s.Model = "SM-S9280"
	}
}

func (s Spec) Validate() error {
	if !validNamePattern.MatchString(s.Name) {
		return fmt.Errorf("invalid sandbox container name %q", s.Name)
	}
	if strings.TrimSpace(s.Image) == "" || strings.HasPrefix(s.Image, "-") || strings.ContainsAny(s.Image, " \t\r\n") {
		return fmt.Errorf("invalid sandbox image %q", s.Image)
	}
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("sandbox port must be 1–65535")
	}
	if s.Width < 320 || s.Width > 7680 || s.Height < 320 || s.Height > 4320 || s.DPI < 72 || s.DPI > 960 {
		return fmt.Errorf("invalid sandbox display geometry %dx%d@%ddpi", s.Width, s.Height, s.DPI)
	}
	if !validNamePattern.MatchString(s.Brand) || !validNamePattern.MatchString(s.Model) {
		return fmt.Errorf("invalid device fingerprint %s/%s", s.Brand, s.Model)
	}
	return nil
}

func (s Spec) Serial() string {
	return fmt.Sprintf("127.0.0.1:%d", s.Port)
}

func (s Spec) runDocker(ctx context.Context, args ...string) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, s.DockerPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		return "", fmt.Errorf("docker %s: %w (%s)", args[0], err, msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// Inspect reports whether the configured Redroid container is currently running.
func (s Spec) Inspect(ctx context.Context) (Status, error) {
	if err := s.Validate(); err != nil {
		return Status{}, err
	}
	st := Status{Name: s.Name, Serial: s.Serial(), Image: s.Image}
	if _, err := exec.LookPath(s.DockerPath); err != nil {
		st.Detail = "docker CLI not installed"
		return st, nil
	}
	out, err := s.runDocker(ctx, "inspect", "-f", "{{.State.Running}}|{{.Config.Image}}", s.Name)
	if err != nil {
		st.Detail = "container not created"
		return st, nil
	}
	parts := strings.SplitN(out, "|", 2)
	st.Running = parts[0] == "true"
	if len(parts) == 2 && parts[1] != "" {
		st.Image = parts[1]
	}
	if st.Running {
		st.Detail = "running on " + st.Serial
	} else {
		st.Detail = "stopped"
	}
	return st, nil
}

// Up starts or creates the Redroid container and connects ADB when available.
func (s Spec) Up(ctx context.Context) (Status, error) {
	if err := s.Validate(); err != nil {
		return Status{}, err
	}
	args := []string{
		"run", "-d", "--privileged",
		"--name", s.Name,
		"-p", fmt.Sprintf("127.0.0.1:%d:5555", s.Port),
	}
	if s.DataDir != "" {
		if err := os.MkdirAll(s.DataDir, 0700); err != nil {
			return Status{}, err
		}
		abs, err := filepath.Abs(s.DataDir)
		if err != nil {
			return Status{}, err
		}
		args = append(args, "-v", abs+":/data")
	}
	args = append(args,
		s.Image,
		"androidboot.redroid_width="+strconv.Itoa(s.Width),
		"androidboot.redroid_height="+strconv.Itoa(s.Height),
		"androidboot.redroid_dpi="+strconv.Itoa(s.DPI),
		"androidboot.redroid_gpu_mode=host",
		"ro.product.brand="+s.Brand,
		"ro.product.manufacturer="+s.Brand,
		"ro.product.model="+s.Model,
	)
	_, _ = s.runDocker(ctx, "rm", "-f", s.Name)
	if _, err := s.runDocker(ctx, args...); err != nil {
		return Status{}, err
	}
	if adbBin, err := exec.LookPath(s.ADBPath); err == nil {
		adbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_ = exec.CommandContext(adbCtx, adbBin, "connect", s.Serial()).Run()
		cancel()
	}
	return Status{Running: true, Name: s.Name, Serial: s.Serial(), Image: s.Image, Detail: "started on " + s.Serial()}, nil
}

// Down stops and removes the Redroid container.
func (s Spec) Down(ctx context.Context) error {
	if err := s.Validate(); err != nil {
		return err
	}
	_, err := s.runDocker(ctx, "rm", "-f", s.Name)
	return err
}
