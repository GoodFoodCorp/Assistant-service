package restaurantclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListRestaurants_KeepsActiveOnes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/restaurants" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`[
			{"id":"a","name":"Good Food République","address":"12 place de la République","city":"Paris","isActive":true},
			{"id":"b","name":"Fermé","city":"Lyon","isActive":false},
			{"id":"","name":"Sans id","isActive":true}
		]`))
	}))
	defer srv.Close()

	got, err := New(srv.URL).ListRestaurants(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "a" || got[0].City != "Paris" || got[0].Address != "12 place de la République" {
		t.Errorf("got %+v", got)
	}
}

func TestListRestaurants_Errors(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) }))
	defer down.Close()
	if _, err := New(down.URL).ListRestaurants(context.Background()); err == nil {
		t.Error("a 502 must be an error")
	}
	if _, err := New("http://127.0.0.1:1").ListRestaurants(context.Background()); err == nil {
		t.Error("unreachable must be an error")
	}
}

func TestQuote_MapsTheAnswerAndEscapesInputs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/restaurants/r%2F1/quote" || r.URL.Query().Get("address") != "12 rue A & B" {
			t.Errorf("url = %s", r.URL.String())
		}
		_, _ = w.Write([]byte(`{"canOrder":false,"refusal":"CLOSED","distanceKm":2.5,"deliveryFeeCents":250,"minimumOrderCents":1500,"estimatedDeliveryMinutes":35}`))
	}))
	defer srv.Close()

	q, err := New(srv.URL).Quote(context.Background(), "r/1", "12 rue A & B")
	if err != nil {
		t.Fatal(err)
	}
	if q.CanOrder || q.Refusal != "CLOSED" || q.DistanceKm == nil || *q.DistanceKm != 2.5 ||
		q.DeliveryFeeCents != 250 || q.MinimumOrderCents != 1500 || q.EstimatedMinutes != 35 {
		t.Errorf("got %+v", q)
	}
}

func TestQuote_NoRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"canOrder":true,"refusal":null}`))
	}))
	defer srv.Close()
	q, err := New(srv.URL).Quote(context.Background(), "r", "a")
	if err != nil || !q.CanOrder || q.Refusal != "" || q.DistanceKm != nil {
		t.Errorf("got %+v, %v", q, err)
	}
}

func TestQuote_Errors(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer down.Close()
	if _, err := New(down.URL).Quote(context.Background(), "r", "a"); err == nil {
		t.Error("a 500 must be an error")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) }))
	defer bad.Close()
	if _, err := New(bad.URL).Quote(context.Background(), "r", "a"); err == nil {
		t.Error("invalid JSON must be an error")
	}
	if _, err := New("http://bad host").Quote(context.Background(), "r", "a"); err == nil {
		t.Error("a bad URL must be an error")
	}
}

func TestSuggestAddresses_ForwardsTheClientIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/restaurants/address-suggestions" || r.URL.Query().Get("q") != "12 rue" || r.URL.Query().Get("limit") != "5" {
			t.Errorf("url = %s", r.URL.String())
		}
		if got := r.Header.Get("X-Forwarded-For"); got != "7.7.7.7" {
			t.Errorf("X-Forwarded-For = %q", got)
		}
		_, _ = w.Write([]byte(`[{"label":"12 rue A, Paris"},{"label":"12 rue B, Lyon"}]`))
	}))
	defer srv.Close()
	got, err := New(srv.URL).SuggestAddresses(context.Background(), "12 rue", "7.7.7.7")
	if err != nil || len(got) != 2 || got[0] != "12 rue A, Paris" || got[1] != "12 rue B, Lyon" {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestSuggestAddresses_NoClientIPHeaderAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" {
			t.Error("no client IP, no header")
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	got, err := New(srv.URL).SuggestAddresses(context.Background(), "x", "")
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
	if _, err := New("http://127.0.0.1:1").SuggestAddresses(context.Background(), "x", ""); err == nil {
		t.Error("unreachable must be an error")
	}
}
