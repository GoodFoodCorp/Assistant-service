package userclient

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
		assert.Equal(t, "/api/users/me/addresses", r.URL.Path)
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"), "the customer's own token is forwarded")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDefaultAddress(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"default wins":    {`[{"full_address":"1 rue A"},{"full_address":"2 rue B","is_default":true}]`, "2 rue B"},
		"first when none": {`[{"full_address":"1 rue A"},{"full_address":"2 rue B"}]`, "1 rue A"},
		"no address":      {`[]`, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := New(serve(t, 200, c.body).URL).DefaultAddress(context.Background(), "tok")
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestDefaultAddress_Errors(t *testing.T) {
	got, err := New("http://127.0.0.1:1").DefaultAddress(context.Background(), "")
	assert.NoError(t, err)
	assert.Empty(t, got, "no token, no call")

	_, err = New(serve(t, 500, "").URL).DefaultAddress(context.Background(), "tok")
	assert.ErrorContains(t, err, "returned 500")
	_, err = New(serve(t, 200, "{").URL).DefaultAddress(context.Background(), "tok")
	assert.ErrorContains(t, err, "invalid user-service response")
	_, err = New("http://127.0.0.1:1").DefaultAddress(context.Background(), "tok")
	assert.ErrorContains(t, err, "unreachable")
	_, err = New("http://bad host").DefaultAddress(context.Background(), "tok")
	assert.Error(t, err)
}
