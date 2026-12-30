package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	t.Setenv("MESHALERTS_CONTACT", "test@example.invalid")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.DryRun {
		t.Error("dry run must be the default, so a fresh install cannot transmit by accident")
	}
	if c.County != "50" || c.MaxBytes != 200 || c.MinGap != 30*time.Second || c.HopLimit != 3 {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if c.Location.String() != "Europe/Oslo" {
		t.Errorf("time zone = %v", c.Location)
	}
	if !c.Enabled("anything") {
		t.Error("all sources should be enabled by default")
	}
}

func TestContactIsRequired(t *testing.T) {
	t.Setenv("MESHALERTS_CONTACT", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error")
	}
}

func TestTransmittingNeedsNodeAndChannel(t *testing.T) {
	t.Setenv("MESHALERTS_CONTACT", "test@example.invalid")
	t.Setenv("MESHALERTS_DRY_RUN", "false")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "NODE_ADDR") || !strings.Contains(err.Error(), "CHANNEL") {
		t.Fatalf("err = %v, want both problems reported", err)
	}
	t.Setenv("MESHALERTS_NODE_ADDR", "node.example.invalid")
	t.Setenv("MESHALERTS_CHANNEL", "Varsel")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.NodeAddr != "node.example.invalid:4403" {
		t.Errorf("default port not added: %q", c.NodeAddr)
	}
}

func TestRejectsBadValues(t *testing.T) {
	t.Setenv("MESHALERTS_CONTACT", "test@example.invalid")
	for key, bad := range map[string]string{
		"MESHALERTS_MAX_BYTES":    "234", // over what one packet carries
		"MESHALERTS_HOP_LIMIT":    "8",
		"MESHALERTS_MIN_GAP":      "soon",
		"MESHALERTS_DIGEST_EVERY": "5s",
		"MESHALERTS_DRY_RUN":      "maybe",
		"MESHALERTS_TZ":           "Mars/Olympus",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, bad)
			if _, err := Load(); err == nil {
				t.Errorf("%s=%s was accepted", key, bad)
			}
		})
	}
}

func TestSourcesAndTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MESHALERTS_CONTACT", "test@example.invalid")
	t.Setenv("MESHALERTS_SOURCES", "metalerts, tensio")
	t.Setenv("MESHALERTS_AI_URL", "http://ai.example.invalid:8080/v1/")
	t.Setenv("MESHALERTS_AI_MODEL", "m")
	t.Setenv("MESHALERTS_AI_TOKEN_FILE", path)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Enabled("tensio") || c.Enabled("politiloggen") {
		t.Errorf("sources = %v", c.Sources)
	}
	if c.AI.Token != "s3cret" || c.AI.URL != "http://ai.example.invalid:8080/v1" {
		t.Errorf("AI = %+v", c.AI)
	}
}
