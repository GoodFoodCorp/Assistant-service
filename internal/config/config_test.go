package config

import (
	"testing"
	"time"
)

func TestLoad_AIDefaultsKeepTheDemoProvider(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	for _, k := range []string{"AI_PROVIDER", "AI_BASE_URL", "AI_API_KEY", "AI_MODEL", "AI_TIMEOUT_SECONDS"} {
		t.Setenv(k, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AIProvider != "" || cfg.AIBaseURL != "" || cfg.AIModel != "" || cfg.AITimeout != 0 {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoad_ReadsAIProviderSettings(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	t.Setenv("AI_PROVIDER", "anthropic")
	t.Setenv("AI_API_KEY", "sk-ant-x")
	t.Setenv("AI_MODEL", "claude-haiku-5-5")
	t.Setenv("AI_TIMEOUT_SECONDS", "120")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AIProvider != "anthropic" || cfg.AIAPIKey != "sk-ant-x" || cfg.AIModel != "claude-haiku-5-5" || cfg.AITimeout != 120*time.Second {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoad_RejectsBadTimeout(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	for _, v := range []string{"abc", "0", "-5"} {
		t.Setenv("AI_TIMEOUT_SECONDS", v)
		if _, err := Load(); err == nil {
			t.Errorf("AI_TIMEOUT_SECONDS=%q should be rejected", v)
		}
	}
}

func TestLoad_RequiresJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	t.Setenv("AI_TIMEOUT_SECONDS", "")
	if _, err := Load(); err == nil {
		t.Fatal("a missing JWT_SECRET must be refused")
	}
}

func TestLoad_DefaultsAndOverrides(t *testing.T) {
	t.Setenv("JWT_SECRET", "s")
	t.Setenv("AI_TIMEOUT_SECONDS", "")
	for _, k := range []string{"PORT", "ASSISTANT_HISTORY_KEY", "CHAT_MESSAGES_PER_MINUTE", "CHAT_MESSAGES_BURST", "LOG_LEVEL"} {
		t.Setenv(k, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8093" || cfg.HistoryKey != "s" || cfg.ChatPerMinute != 12 || cfg.ChatBurst != 6 || cfg.LogLevel != "info" {
		t.Errorf("defaults wrong: %+v", cfg)
	}

	t.Setenv("PORT", "9000")
	t.Setenv("ASSISTANT_HISTORY_KEY", "hk")
	t.Setenv("CHAT_MESSAGES_PER_MINUTE", "30")
	t.Setenv("CHAT_MESSAGES_BURST", "abc")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9000" || cfg.HistoryKey != "hk" || cfg.ChatPerMinute != 30 || cfg.ChatBurst != 6 {
		t.Errorf("overrides wrong: %+v", cfg)
	}
}

func TestGetEnvInt_IgnoresNonPositive(t *testing.T) {
	t.Setenv("X_INT", "-3")
	if got := getEnvInt("X_INT", 7); got != 7 {
		t.Errorf("got %d", got)
	}
	t.Setenv("X_INT", "4")
	if got := getEnvInt("X_INT", 7); got != 4 {
		t.Errorf("got %d", got)
	}
}
