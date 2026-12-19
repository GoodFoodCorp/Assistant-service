package paymentclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/payments/methods", r.URL.Path)
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"), "the customer's own token is forwarded")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDefaultPaymentMethod(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"default wins":    {`[{"brand":"Visa","last4":"1111"},{"brand":"Mastercard","last4":"4242","is_default":true}]`, "Mastercard •••• 4242"},
		"first when none": {`[{"brand":"Visa","last4":"1111"},{"brand":"Amex","last4":"0005"}]`, "Visa •••• 1111"},
		"no saved card":   {`[]`, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := New(serve(t, 200, c.body).URL).DefaultPaymentMethod(context.Background(), "tok")
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestDefaultPaymentMethod_Errors(t *testing.T) {
	got, err := New("http://127.0.0.1:1").DefaultPaymentMethod(context.Background(), "")
	assert.NoError(t, err)
	assert.Empty(t, got, "no token, no call")

	_, err = New(serve(t, 503, "").URL).DefaultPaymentMethod(context.Background(), "tok")
	assert.ErrorContains(t, err, "returned 503")
	_, err = New(serve(t, 200, "{").URL).DefaultPaymentMethod(context.Background(), "tok")
	assert.ErrorContains(t, err, "invalid payment-service response")
	_, err = New("http://127.0.0.1:1").DefaultPaymentMethod(context.Background(), "tok")
	assert.ErrorContains(t, err, "unreachable")
	_, err = New("http://bad host").DefaultPaymentMethod(context.Background(), "tok")
	assert.Error(t, err)
}
