//go:build integration

package integration

import (
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const adminPath = "/api/chat/admin/settings"

func TestAdminSettingsRequireAdminRole(t *testing.T) {
	s := start(t, newFakeLLM(t, alwaysText("ok")), stackOpts{})
	customer := token(t, "customer-1")
	for _, req := range []struct{ method, path string }{
		{http.MethodGet, adminPath}, {http.MethodPut, adminPath},
		{http.MethodDelete, adminPath}, {http.MethodPost, adminPath + "/test"},
	} {
		r := s.do(t, req.method, req.path, customer, map[string]any{"provider": "demo"})
		assert.Equal(t, http.StatusForbidden, r.Status, req.method+" "+req.path)
	}
	assert.Equal(t, http.StatusUnauthorized, s.do(t, http.MethodGet, adminPath, "", nil).Status)
	_, err := os.Stat(s.SettingsFile)
	assert.True(t, os.IsNotExist(err), "a refused request writes nothing")
}

func TestAdminSettingsLifecycle(t *testing.T) {
	envLLM := newFakeLLM(t, alwaysText("reply from the env model"))
	adminLLM := newFakeLLM(t, alwaysText("reply from the admin model"))
	s := start(t, envLLM, stackOpts{})
	admin, customer := token(t, "admin-1", "admin"), token(t, "customer-1")

	// Starts from the environment; the key is never returned, only a hint.
	r := s.do(t, http.MethodGet, adminPath, admin, nil)
	require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
	view := r.json(t)["settings"].(map[string]any)
	assert.Equal(t, "env", view["source"])
	assert.Equal(t, true, view["has_key"])
	assert.Equal(t, "1234", view["key_hint"])
	assert.NotContains(t, string(r.Raw), fakeLLMKey)
	assert.NotEmpty(t, r.json(t)["providers"])
	assert.Contains(t, s.chat(t, customer, "", user("Bonjour")).json(t)["content"], "env model")

	// Invalid choices are refused and change nothing.
	assert.Equal(t, http.StatusBadRequest, s.do(t, http.MethodPut, adminPath, admin, map[string]any{"provider": "nope"}).Status)
	assert.Equal(t, http.StatusBadRequest, s.do(t, http.MethodPut, adminPath, admin, map[string]any{"provider": "openai-compatible", "base_url": "ftp://x"}).Status)
	assert.Equal(t, http.StatusBadRequest, s.do(t, http.MethodPut, adminPath, admin, map[string]any{"provider": "openai"}).Status, "openai needs a key")
	assert.Equal(t, http.StatusBadRequest, s.do(t, http.MethodPut, adminPath, admin, "{bad").Status)
	_, err := os.Stat(s.SettingsFile)
	assert.True(t, os.IsNotExist(err))

	// A valid choice is applied immediately and saved, key included, owner-only.
	r = s.do(t, http.MethodPut, adminPath, admin, map[string]any{
		"provider": "openai-compatible", "base_url": adminLLM.srv.URL, "api_key": "sk-fake-admin-9876", "model": "admin-model",
	})
	require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
	assert.Equal(t, "admin", r.json(t)["source"])
	assert.Equal(t, "9876", r.json(t)["key_hint"])
	assert.NotContains(t, string(r.Raw), "sk-fake-admin")
	assert.Contains(t, s.chat(t, customer, "", user("Bonjour")).json(t)["content"], "admin model")
	require.Equal(t, 1, adminLLM.count())
	assert.Equal(t, "Bearer sk-fake-admin-9876", adminLLM.call(0).Auth)
	assert.Equal(t, "admin-model", adminLLM.call(0).Model)
	info, err := os.Stat(s.SettingsFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// The built-in test endpoint goes through the live provider.
	r = s.do(t, http.MethodPost, adminPath+"/test", admin, nil)
	require.Equal(t, http.StatusOK, r.Status)
	assert.Equal(t, true, r.json(t)["ok"])
	assert.Equal(t, 2, adminLLM.count())

	// Reset: back to the environment, file removed.
	r = s.do(t, http.MethodDelete, adminPath, admin, nil)
	require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
	assert.Equal(t, "env", r.json(t)["source"])
	_, err = os.Stat(s.SettingsFile)
	assert.True(t, os.IsNotExist(err))
	assert.Contains(t, s.chat(t, customer, "", user("Bonjour")).json(t)["content"], "env model")
}

func TestAdminChoiceSurvivesARestart(t *testing.T) {
	adminLLM := newFakeLLM(t, alwaysText("reply from the admin model"))
	first := start(t, nil, stackOpts{})
	admin := token(t, "admin-1", "admin")
	r := first.do(t, http.MethodPut, adminPath, admin, map[string]any{
		"provider": "openai-compatible", "base_url": adminLLM.srv.URL, "api_key": "sk-fake-admin-9876", "model": "m",
	})
	require.Equal(t, http.StatusOK, r.Status, string(r.Raw))

	// A new process reading the same settings file (the volume) picks it up.
	second := start(t, nil, stackOpts{settingsFile: first.SettingsFile})
	view := second.do(t, http.MethodGet, adminPath, admin, nil).json(t)["settings"].(map[string]any)
	assert.Equal(t, "admin", view["source"])
	assert.Equal(t, "9876", view["key_hint"])
	assert.Contains(t, second.chat(t, token(t, "c"), "", user("Bonjour")).json(t)["content"], "admin model")
}

func TestAdminTestEndpointReportsModelFailure(t *testing.T) {
	llm := newFakeLLM(t, func(int, llmCall) (int, any) {
		return 401, map[string]any{"error": map[string]any{"message": "invalid api key"}}
	})
	s := start(t, llm, stackOpts{})
	r := s.do(t, http.MethodPost, adminPath+"/test", token(t, "admin-1", "admin"), nil)
	require.Equal(t, http.StatusOK, r.Status)
	body := r.json(t)
	assert.Equal(t, false, body["ok"])
	assert.Contains(t, body["message"], "invalid api key")
}
