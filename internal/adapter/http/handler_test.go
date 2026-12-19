package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rs/zerolog"

	"goodfood/assistant-service/internal/adapter/llmclient"
	"goodfood/assistant-service/internal/application"
	"goodfood/assistant-service/internal/domain"
)

type stubWorld struct{}

func (stubWorld) RecentOrders(context.Context, string) ([]domain.OrderSummary, error) {
	return nil, nil
}
func (stubWorld) MenuForRestaurant(context.Context, string) ([]domain.MenuItemSummary, error) {
	return nil, nil
}
func (stubWorld) DefaultPaymentMethod(context.Context, string) (string, error) { return "", nil }
func (stubWorld) DefaultAddress(context.Context, string) (string, error)       { return "", nil }
func (stubWorld) ListRestaurants(context.Context) ([]domain.RestaurantSummary, error) {
	return nil, nil
}

func chatRouter() http.Handler {
	w := stubWorld{}
	uc := application.NewUseCases(llmclient.NewFakeProvider(), w, w, w, w, w)
	return NewRouter(NewChatHandler(uc), NewAdminHandler(nil), testJWT, NewRateLimiter(60, 10), zerolog.Nop())
}

var testJWT = JWTConfig{Secret: "secret", Issuer: "goodfood-auth", Audience: "goodfood-api"}

func signToken(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("secret"))
	require.NoError(t, err)
	return tok
}

func validClaims() jwt.MapClaims {
	return jwt.MapClaims{"sub": "u1", "role_slugs": []any{"User", 42}, "typ": "access", "iss": "goodfood-auth", "aud": "goodfood-api", "exp": time.Now().Add(time.Hour).Unix()}
}

func TestSendMessage_ReturnsTheAssistantReply(t *testing.T) {
	h := chatRouter()
	rec := call(t, h, "POST", "/api/chat/messages", "user", `{"messages":[{"role":"user","content":"Où est le menu ?"}]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out sendMessageResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Equal(t, domain.RoleAssistant, out.Role)
	assert.Contains(t, out.Content, "restaurant")
	assert.Nil(t, out.Proposal)
}

func TestSendMessage_InvalidJSONIsA400(t *testing.T) {
	rec := call(t, chatRouter(), "POST", "/api/chat/messages", "user", `{not json`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "invalid JSON body")
}

func TestSendMessage_DomainErrorIsMapped(t *testing.T) {
	rec := call(t, chatRouter(), "POST", "/api/chat/messages", "user", `{"messages":[]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}

func TestAdminSettings_ResetAndTest(t *testing.T) {
	h := adminRouter(t)
	rec := call(t, h, "DELETE", "/api/chat/admin/settings/", "admin", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var view aiSettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
	assert.Equal(t, "env", view.Source)

	rec = call(t, h, "POST", "/api/chat/admin/settings/test", "admin", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, true, res["ok"])

	assert.Equal(t, http.StatusForbidden, call(t, h, "DELETE", "/api/chat/admin/settings/", "user", "").Code)
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/chat/admin/settings/test", "user", "").Code)
}

func TestAdminSettings_PutInvalidJSONIsA400(t *testing.T) {
	rec := call(t, adminRouter(t), "PUT", "/api/chat/admin/settings/", "admin", `nope`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestHealthEndpointsNeedNoAuth(t *testing.T) {
	h := adminRouter(t)
	for path, status := range map[string]string{"/healthz": "ok", "/readyz": "ready"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "GET", path, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), status)
		assert.NotEmpty(t, rec.Header().Get("X-Request-ID"))
	}
}

func TestRequestID_IsPropagated(t *testing.T) {
	h := adminRouter(t)
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/healthz", nil)
	req.Header.Set("X-Request-ID", "abc-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, "abc-123", rec.Header().Get("X-Request-ID"))
}

func authenticate(req *http.Request) (*httptest.ResponseRecorder, *http.Request) {
	rec := httptest.NewRecorder()
	var seen *http.Request
	Auth(testJWT)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r })).ServeHTTP(rec, req)
	return rec, seen
}

func TestAuth_AcceptsBearerAndStoresTheActor(t *testing.T) {
	tok := signToken(t, validClaims())
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-Forwarded-For", "1.2.3.4, 5.6.7.8")
	rec, seen := authenticate(req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, seen)
	actor := actorFrom(seen)
	assert.Equal(t, "u1", actor.UserID)
	assert.Equal(t, []string{"user"}, actor.RoleSlugs, "roles are lower-cased, non-strings ignored")
	assert.Equal(t, tok, actor.Token)
	assert.Equal(t, "5.6.7.8", actor.ClientIP)
}

func TestAuth_AcceptsTheCookie(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "auth_token", Value: signToken(t, validClaims())})
	rec, seen := authenticate(req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotNil(t, seen)
}

func TestAuth_RefusesBadTokens(t *testing.T) {
	noSub := validClaims()
	delete(noSub, "sub")
	refresh := validClaims()
	refresh["typ"] = "refresh"
	expired := validClaims()
	expired["exp"] = time.Now().Add(-time.Hour).Unix()
	otherAud := validClaims()
	otherAud["aud"] = "someone-else"

	cases := map[string]struct {
		token string
		msg   string
	}{
		"missing":  {"", "missing authentication token"},
		"garbage":  {"garbage", "invalid or expired token"},
		"refresh":  {signToken(t, refresh), "invalid or expired token"},
		"expired":  {signToken(t, expired), "invalid or expired token"},
		"audience": {signToken(t, otherAud), "invalid or expired token"},
		"no sub":   {signToken(t, noSub), "token has no subject"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), "GET", "/", nil)
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
			rec, seen := authenticate(req)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Nil(t, seen, "the handler must not run")
			assert.Contains(t, rec.Body.String(), c.msg)
		})
	}
}

func TestParseAccessToken_RefusesUnsignedAndWrongAlgorithm(t *testing.T) {
	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, validClaims()).SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)
	_, err = parseAccessToken(unsigned, testJWT)
	assert.Error(t, err)

	hs512, err := jwt.NewWithClaims(jwt.SigningMethodHS512, validClaims()).SignedString([]byte("secret"))
	require.NoError(t, err)
	_, err = parseAccessToken(hs512, testJWT)
	assert.Error(t, err)

	_, err = parseAccessToken(signToken(t, validClaims()), testJWT)
	assert.NoError(t, err)
}

func TestWriteDomainError_StatusPerCode(t *testing.T) {
	cases := []struct {
		err    error
		status int
		msg    string
	}{
		{domain.NewValidationError("bad"), http.StatusBadRequest, "bad"},
		{domain.NewForbiddenError("no"), http.StatusForbidden, "no"},
		{domain.NewUpstreamError("down"), http.StatusBadGateway, "down"},
		{&domain.Error{Code: "OTHER", Message: "x"}, http.StatusInternalServerError, "x"},
		{errors.New("secret detail"), http.StatusInternalServerError, "internal server error"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.WithValue(context.Background(), ctxKeyRequestID, "rid"), "GET", "/", nil)
		writeDomainError(rec, req, c.err)
		assert.Equal(t, c.status, rec.Code)
		var body errorResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, c.msg, body.Error)
		assert.Equal(t, "rid", body.RequestID)
	}
}

func TestDTOConversions(t *testing.T) {
	msgs := sendMessageRequest{Messages: []chatMessageRequest{{Role: "user", Content: "hi", Signature: "s"}}}.toMessages()
	assert.Equal(t, []domain.Message{{Role: "user", Content: "hi", Signature: "s"}}, msgs)
	assert.Empty(t, sendMessageRequest{}.toMessages())

	assert.Nil(t, toProposalResponse(nil))
	p := toProposalResponse(&domain.OrderProposal{
		RestaurantID: "r", RestaurantName: "R", DeliveryAddress: "addr", TotalAmountCents: 1500, PaymentMethod: "Visa", DeliveryFeeCents: 200, EstimatedMinutes: 30, NeedsCard: true,
		Items: []domain.ProposedItem{{MenuItemID: "m", MenuItemName: "Pizza", Quantity: 2, UnitPriceCents: 750}},
	})
	require.NotNil(t, p)
	assert.Equal(t, "r", p.RestaurantID)
	assert.Equal(t, int64(1500), p.TotalAmountCents)
	assert.True(t, p.NeedsCard)
	assert.Equal(t, []proposedItemResponse{{MenuItemID: "m", MenuItemName: "Pizza", Quantity: 2, UnitPriceCents: 750}}, p.Items)

	assert.Nil(t, toDishesResponse(nil))
	dishes := toDishesResponse([]domain.DishCard{{ID: "d", RestaurantID: "r", RestaurantName: "R", Name: "N", Description: "D", Category: "C", PriceCents: 9}})
	assert.Equal(t, []dishCardResponse{{ID: "d", RestaurantID: "r", RestaurantName: "R", Name: "N", Description: "D", Category: "C", PriceCents: 9}}, dishes)

	assert.Nil(t, toChoicesResponse(nil))
	assert.Equal(t, []restaurantChoiceResponse{{ID: "a", Name: "A", City: "Paris"}}, toChoicesResponse([]domain.RestaurantSummary{{ID: "a", Name: "A", City: "Paris", Address: "x"}}))
}

func TestClientIP(t *testing.T) {
	cases := []struct{ fwd, remote, want string }{
		{"", "9.9.9.9:1234", "9.9.9.9"},
		{"", "nohostport", "nohostport"},
		{"1.1.1.1, 2.2.2.2", "9.9.9.9:1", "2.2.2.2"},
		{"1.1.1.1, not-an-ip", "9.9.9.9:1", "9.9.9.9"},
	}
	for _, c := range cases {
		r := httptest.NewRequestWithContext(context.Background(), "GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.fwd != "" {
			r.Header.Set("X-Forwarded-For", c.fwd)
		}
		assert.Equal(t, c.want, clientIP(r), c.fwd+"|"+c.remote)
	}
}

func TestLimit_Answers429WithRetryAfter(t *testing.T) {
	l := NewRateLimiter(60, 2)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	calls := 0
	h := l.Limit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(http.StatusNoContent) }))
	do := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "POST", "/", strings.NewReader("")))
		return rec
	}
	assert.Equal(t, http.StatusNoContent, do().Code)
	assert.Equal(t, http.StatusNoContent, do().Code)
	rec := do()
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "2", rec.Header().Get("Retry-After"))
	assert.Equal(t, 2, calls)
	now = now.Add(2 * time.Second)
	assert.Equal(t, http.StatusNoContent, do().Code, "tokens refill over time")
}

func TestRateLimiter_DropsIdleBucketsWhenFull(t *testing.T) {
	l := NewRateLimiter(60, 1)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < maxTrackedUsers; i++ {
		l.buckets[string(rune('a'))+time.Duration(i).String()] = &bucket{tokens: 1, last: now}
	}
	now = now.Add(time.Hour)
	ok, _ := l.allow("newcomer")
	assert.True(t, ok)
	assert.Len(t, l.buckets, 1, "idle buckets are dropped, only the newcomer stays")
}
