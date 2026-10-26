package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/config"
)

func TestBundleCheckLoadsAVerifiedBundle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	if err := bundle.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	if err := bundleCommand(context.Background(), []string{"check", dir}, config.Config{}); err != nil {
		t.Fatal(err)
	}
	err := bundleCommand(context.Background(), []string{"run", dir}, config.Config{})
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("run without a target: %v", err)
	}
}
