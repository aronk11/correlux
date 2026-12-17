package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAMistypedOptionIsNamedAndTheLikelyOneSuggested(t *testing.T) {
	_, err := Load(writeConfig(t, "thme: dark\n"))
	if err == nil {
		t.Fatal("a mistyped option must be reported")
	}
	msg := err.Error()
	if !strings.Contains(msg, `unknown option "thme"; did you mean "theme"?`) {
		t.Errorf("got %q", msg)
	}
	if strings.Contains(msg, "JSON") {
		t.Errorf("the user wrote YAML; the message must not talk about JSON: %q", msg)
	}
}

func TestANestedTypoIsSuggestedToo(t *testing.T) {
	_, err := Load(writeConfig(t, "dangerousActions:\n  readOnyl: true\n"))
	if err == nil || !strings.Contains(err.Error(), `did you mean "readOnly"?`) {
		t.Errorf("got %v", err)
	}
}

func TestAnOptionNothingResemblesGetsNoGuess(t *testing.T) {
	_, err := Load(writeConfig(t, "telemetryEndpoint: x\n"))
	if err == nil || strings.Contains(err.Error(), "did you mean") {
		t.Errorf("got %v", err)
	}
}

func TestAnUnknownThemeIsReplacedAndSaidSo(t *testing.T) {
	cfg, err := Load(writeConfig(t, "theme: solarized\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != ThemeAuto || len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "solarized") {
		t.Errorf("theme %q, warnings %v", cfg.Theme, cfg.Warnings)
	}
}
