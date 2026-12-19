package menuclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMenuForRestaurant_MapsItemsAndEscapesTheId(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/menu", r.URL.Path)
		assert.Equal(t, "r 1&x", r.URL.Query().Get("restaurantId"))
		_, _ = w.Write([]byte(`[{"id":"m1","name":"Pizza","description":"Fine","price_cents":1200,"category":"Plats","available":true}]`))
	}))
	defer srv.Close()

	got, err := New(srv.URL).MenuForRestaurant(context.Background(), "r 1&x")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "m1", got[0].ID)
	assert.Equal(t, "Pizza", got[0].Name)
	assert.Equal(t, int64(1200), got[0].PriceCents)
	assert.True(t, got[0].Available)
}

func TestMenuForRestaurant_CapsTheMenu(t *testing.T) {
	var parts []string
	for i := 0; i < maxMenuItems+10; i++ {
		parts = append(parts, fmt.Sprintf(`{"id":"m%d","name":"n"}`, i))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[" + strings.Join(parts, ",") + "]"))
	}))
	defer srv.Close()
	got, err := New(srv.URL).MenuForRestaurant(context.Background(), "r")
	require.NoError(t, err)
	assert.Len(t, got, maxMenuItems)
}

func TestMenuForRestaurant_Errors(t *testing.T) {
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer status.Close()
	_, err := New(status.URL).MenuForRestaurant(context.Background(), "r")
	assert.ErrorContains(t, err, "returned 500")

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) }))
	defer bad.Close()
	_, err = New(bad.URL).MenuForRestaurant(context.Background(), "r")
	assert.ErrorContains(t, err, "invalid menu-service response")

	_, err = New("http://127.0.0.1:1").MenuForRestaurant(context.Background(), "r")
	assert.ErrorContains(t, err, "unreachable")

	_, err = New("http://bad host").MenuForRestaurant(context.Background(), "r")
	assert.Error(t, err)
}
