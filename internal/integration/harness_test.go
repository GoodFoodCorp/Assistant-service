//go:build integration

// Package integration drives the real HTTP stack of assistant-service (router,
// JWT auth, rate limiter, use cases, real HTTP clients, admin settings with the
// real JSON file store) against in-process fake servers standing in for the
// language model and for the order, menu, payment, user and franchise services.
//
// The service owns no database or broker, so nothing needs TEST_DATABASE_URL
// and friends: each test builds its own stack, with its own temp directory,
// and can run in any order, any number of times. No real LLM is ever called
// and every key and secret below is a fake value.
package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	httpadapter "goodfood/assistant-service/internal/adapter/http"
	"goodfood/assistant-service/internal/adapter/llmclient"
	"goodfood/assistant-service/internal/adapter/menuclient"
	"goodfood/assistant-service/internal/adapter/orderclient"
	"goodfood/assistant-service/internal/adapter/paymentclient"
	"goodfood/assistant-service/internal/adapter/restaurantclient"
	"goodfood/assistant-service/internal/adapter/settingsstore"
	"goodfood/assistant-service/internal/adapter/userclient"
	"goodfood/assistant-service/internal/application"
	"goodfood/assistant-service/internal/config"
	"goodfood/assistant-service/internal/domain"
)

const (
	testSecret   = "integration-test-secret-not-real"
	testIssuer   = "goodfood-auth"
	testAudience = "goodfood-api"
	fakeLLMKey   = "sk-fake-integration-1234"
)

// ---- fake language model (OpenAI chat-completions dialect) ----

type llmCall struct {
	Auth     string
	Model    string
	Messages []struct{ Role, Content string }
	Tools    []json.RawMessage
}

type fakeLLM struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []llmCall
	handle func(n int, c llmCall) (int, any)
}

func newFakeLLM(t *testing.T, handle func(n int, c llmCall) (int, any)) *fakeLLM {
	t.Helper()
	f := &fakeLLM{handle: handle}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		c := llmCall{Auth: r.Header.Get("Authorization"), Model: body.Model, Tools: body.Tools}
		for _, m := range body.Messages {
			c.Messages = append(c.Messages, struct{ Role, Content string }{m.Role, m.Content})
		}
		f.mu.Lock()
		f.calls = append(f.calls, c)
		n := len(f.calls)
		f.mu.Unlock()
		status, payload := f.handle(n, c)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeLLM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeLLM) call(i int) llmCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[i]
}

func (c llmCall) system() string {
	for _, m := range c.Messages {
		if m.Role == "system" {
			return m.Content
		}
	}
	return ""
}

func (c llmCall) roles() []string {
	var out []string
	for _, m := range c.Messages {
		out = append(out, m.Role)
	}
	return out
}

func textReply(s string) (int, any) {
	return 200, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": s}}}}
}

func toolReply(name string, args any) (int, any) {
	raw, _ := json.Marshal(args)
	return 200, map[string]any{"choices": []any{map[string]any{"message": map[string]any{
		"role": "assistant", "content": "",
		"tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": name, "arguments": string(raw)}}},
	}}}}
}

func alwaysText(s string) func(int, llmCall) (int, any) {
	return func(int, llmCall) (int, any) { return textReply(s) }
}

// ---- fake business services ----

type downstream struct {
	mu          sync.Mutex
	orderAuth   []string
	paymentAuth []string
	userAuth    []string
	quoteQuery  []string
	suggestXFF  []string

	orders   func(w http.ResponseWriter)
	menu     func(w http.ResponseWriter)
	payments func(w http.ResponseWriter)
	quote    func(w http.ResponseWriter)
	servers  map[string]*httptest.Server
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

const (
	restoID  = "11111111-aaaa-bbbb-cccc-000000000001"
	restoID2 = "22222222-aaaa-bbbb-cccc-000000000002"
)

var defaultMenu = []map[string]any{
	{"id": "m-margherita", "name": "Pizza Margherita", "description": "Tomate, mozzarella", "price_cents": 1100, "category": "Pizzas", "available": true},
	{"id": "m-cola", "name": "Cola", "description": "33cl", "price_cents": 250, "category": "Boissons", "available": true},
	{"id": "m-tiramisu", "name": "Tiramisu", "description": "Maison", "price_cents": 600, "category": "Desserts", "available": false},
}

func newDownstream(t *testing.T) (*downstream, config.Config) {
	t.Helper()
	d := &downstream{servers: map[string]*httptest.Server{}}
	d.orders = func(w http.ResponseWriter) {
		writeJSON(w, []map[string]any{
			{"id": "old00000-0000-0000-0000-000000000000", "status": "DELIVERED", "total_amount_cents": 900, "placed_at": "2026-01-01T10:00:00Z", "items": []map[string]any{{"menu_item_name": "Cola"}}},
			{"id": "abcd1234-0000-0000-0000-000000000000", "status": "PREPARING", "total_amount_cents": 1350, "placed_at": "2026-02-01T10:00:00Z", "items": []map[string]any{{"menu_item_name": "Pizza Margherita"}, {"menu_item_name": "Cola"}}},
		})
	}
	d.menu = func(w http.ResponseWriter) { writeJSON(w, defaultMenu) }
	d.payments = func(w http.ResponseWriter) {
		writeJSON(w, []map[string]any{{"brand": "Mastercard", "last4": "1111", "is_default": false}, {"brand": "Visa", "last4": "4242", "is_default": true}})
	}
	d.quote = func(w http.ResponseWriter) {
		writeJSON(w, map[string]any{"canOrder": true, "deliveryFeeCents": 300, "minimumOrderCents": 200, "estimatedDeliveryMinutes": 35})
	}

	serve := func(name string, h http.HandlerFunc) string {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		d.servers[name] = s
		return s.URL
	}
	cfg := config.Config{
		OrderServiceURL: serve("order", func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			d.orderAuth = append(d.orderAuth, r.Header.Get("Authorization"))
			d.mu.Unlock()
			if r.URL.Path != "/api/orders" {
				http.NotFound(w, r)
				return
			}
			d.orders(w)
		}),
		MenuServiceURL: serve("menu", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/menu" || r.URL.Query().Get("restaurantId") == "" {
				http.NotFound(w, r)
				return
			}
			d.menu(w)
		}),
		PaymentServiceURL: serve("payment", func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			d.paymentAuth = append(d.paymentAuth, r.Header.Get("Authorization"))
			d.mu.Unlock()
			if r.URL.Path != "/api/payments/methods" {
				http.NotFound(w, r)
				return
			}
			d.payments(w)
		}),
		UserServiceURL: serve("user", func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			d.userAuth = append(d.userAuth, r.Header.Get("Authorization"))
			d.mu.Unlock()
			if r.URL.Path != "/api/users/me/addresses" {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, []map[string]any{
				{"is_default": false, "full_address": "5 avenue Foch, 75016 Paris"},
				{"is_default": true, "full_address": "12 rue des Lilas, 69001 Lyon"},
			})
		}),
		FranchiseURL: serve("franchise", func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/restaurants":
				writeJSON(w, []map[string]any{
					{"id": restoID, "name": "Chez Luigi", "address": "1 place Bellecour", "city": "Lyon", "isActive": true},
					{"id": restoID2, "name": "Sushi Lyon", "address": "3 rue Merciere", "city": "Lyon", "isActive": true},
					{"id": "inactive", "name": "Ferme", "isActive": false},
				})
			case r.URL.Path == "/api/restaurants/address-suggestions":
				d.mu.Lock()
				d.suggestXFF = append(d.suggestXFF, r.Header.Get("X-Forwarded-For"))
				d.mu.Unlock()
				writeJSON(w, []map[string]any{{"label": "99 rue Inconnue, 69002 Lyon"}, {"label": "12 rue des Lilas 69001 Lyon"}})
			case strings.HasSuffix(r.URL.Path, "/quote"):
				d.mu.Lock()
				d.quoteQuery = append(d.quoteQuery, r.URL.Query().Get("address"))
				d.mu.Unlock()
				d.quote(w)
			default:
				http.NotFound(w, r)
			}
		}),
	}
	return d, cfg
}

// ---- the service under test ----

type stack struct {
	URL          string
	SettingsFile string
	Down         *downstream
	LLM          *fakeLLM
}

type stackOpts struct {
	settingsFile string // reuse a settings file (restart scenario)
	env          map[string]string
	down         *downstream
	downCfg      *config.Config
}

// start wires the service like cmd/main.go does, with configuration read
// through config.Load from the environment, then serves it over real HTTP.
func start(t *testing.T, llm *fakeLLM, o stackOpts) *stack {
	t.Helper()
	d, dcfg := o.down, config.Config{}
	if d == nil {
		d, dcfg = newDownstream(t)
	} else if o.downCfg != nil {
		dcfg = *o.downCfg
	}
	file := o.settingsFile
	if file == "" {
		file = filepath.Join(t.TempDir(), "ai-settings.json")
	}
	env := map[string]string{
		"JWT_SECRET": testSecret, "AI_BASE_URL": "", "AI_API_KEY": "", "AI_PROVIDER": "",
		"AI_SETTINGS_FILE":      file,
		"ORDER_SERVICE_URL":     dcfg.OrderServiceURL,
		"MENU_SERVICE_URL":      dcfg.MenuServiceURL,
		"PAYMENT_SERVICE_URL":   dcfg.PaymentServiceURL,
		"USER_SERVICE_URL":      dcfg.UserServiceURL,
		"FRANCHISE_SERVICE_URL": dcfg.FranchiseURL,
	}
	if llm != nil {
		env["AI_BASE_URL"] = llm.srv.URL
		env["AI_API_KEY"] = fakeLLMKey
		env["AI_MODEL"] = "fake-model"
	}
	for k, v := range o.env {
		env[k] = v
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	require.NoError(t, err)

	factory := func(s application.AISettings) (domain.LLMProvider, error) {
		p, _, err := llmclient.NewProvider(llmclient.Settings{
			Provider: s.Provider, BaseURL: s.BaseURL, APIKey: s.APIKey, Model: s.Model,
			Timeout: time.Duration(s.TimeoutSeconds) * time.Second,
		})
		return p, err
	}
	sw := llmclient.NewSwitchable(llmclient.NewFakeProvider())
	aiConfig := application.NewAIConfig(application.AISettings{
		Provider: cfg.AIProvider, BaseURL: cfg.AIBaseURL, APIKey: cfg.AIAPIKey, Model: cfg.AIModel,
		TimeoutSeconds: int(cfg.AITimeout / time.Second),
	}, settingsstore.NewFile(cfg.AISettingsFile), sw, factory)
	require.NoError(t, aiConfig.Init())

	uc := application.NewUseCases(sw,
		orderclient.New(cfg.OrderServiceURL), menuclient.New(cfg.MenuServiceURL),
		paymentclient.New(cfg.PaymentServiceURL), userclient.New(cfg.UserServiceURL),
		restaurantclient.New(cfg.FranchiseURL),
	).WithDeliveryChecks(restaurantclient.New(cfg.FranchiseURL)).
		WithHistorySigner(application.NewHistorySigner(cfg.HistoryKey))

	router := httpadapter.NewRouter(httpadapter.NewChatHandler(uc), httpadapter.NewAdminHandler(aiConfig),
		httpadapter.JWTConfig{Secret: cfg.JWTSecret, Issuer: cfg.JWTIssuer, Audience: cfg.JWTAudience},
		httpadapter.NewRateLimiter(cfg.ChatPerMinute, cfg.ChatBurst), zerolog.Nop())
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return &stack{URL: srv.URL, SettingsFile: file, Down: d, LLM: llm}
}

// ---- tokens and requests ----

func token(t *testing.T, sub string, roles ...string) string {
	t.Helper()
	return signToken(t, jwt.MapClaims{
		"sub": sub, "iss": testIssuer, "aud": testAudience, "typ": "access",
		"role_slugs": roles, "exp": time.Now().Add(time.Hour).Unix(),
	}, testSecret)
}

func signToken(t *testing.T, claims jwt.MapClaims, secret string) string {
	t.Helper()
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	require.NoError(t, err)
	return s
}

type response struct {
	Status int
	Header http.Header
	Raw    []byte
}

func (r response) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(r.Raw, &m), string(r.Raw))
	return m
}

func (s *stack) do(t *testing.T, method, path, bearer string, body any, hdr ...string) response {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, s.URL+path, rd)
	require.NoError(t, err)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return response{Status: resp.StatusCode, Header: resp.Header, Raw: raw}
}

type msg struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	Signature string `json:"signature,omitempty"`
}

func (s *stack) chat(t *testing.T, bearer, restaurantID string, msgs ...msg) response {
	t.Helper()
	return s.do(t, http.MethodPost, "/api/chat/messages", bearer,
		map[string]any{"messages": msgs, "restaurant_id": restaurantID})
}

func user(text string) msg { return msg{Role: "user", Content: text} }
