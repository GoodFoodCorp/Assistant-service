//go:build integration

package integration

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func orderArgs(restaurant string, address string, items ...map[string]any) map[string]any {
	a := map[string]any{"items": items, "delivery_address": address}
	if restaurant != "" {
		a["restaurant"] = restaurant
	}
	return a
}

func item(name string, qty int) map[string]any { return map[string]any{"name": name, "quantity": qty} }

func modelCalling(t *testing.T, args map[string]any) *fakeLLM {
	return newFakeLLM(t, func(int, llmCall) (int, any) { return toolReply("propose_order", args) })
}

func TestProposalIsResolvedAgainstTheRealMenuAndServices(t *testing.T) {
	llm := modelCalling(t, orderArgs("", "12 rue des Lilas 69001 Lyon", item("pizza margherita", 2), item("Cola", 1)))
	s := start(t, llm, stackOpts{})

	r := s.do(t, http.MethodPost, "/api/chat/messages", token(t, "customer-1"),
		map[string]any{"messages": []msg{user("Deux margherita et un cola chez moi")}, "restaurant_id": restoID},
		"X-Forwarded-For", "10.0.0.1, 203.0.113.7")
	require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
	body := r.json(t)
	p := body["proposal"].(map[string]any)

	assert.Equal(t, restoID, p["restaurant_id"])
	assert.Equal(t, "Chez Luigi", p["restaurant_name"])
	assert.EqualValues(t, 2200+250, p["total_amount_cents"], "dishes only, priced from the menu")
	assert.EqualValues(t, 300, p["delivery_fee_cents"])
	assert.EqualValues(t, 35, p["estimated_minutes"])
	assert.Equal(t, "Visa •••• 4242", p["payment_method"], "the default card is chosen")
	assert.Equal(t, "12 rue des Lilas 69001 Lyon", p["delivery_address"], "the suggestion that keeps the typed numbers is used")
	assert.NotContains(t, p, "needs_card")

	items := p["items"].([]any)
	require.Len(t, items, 2)
	first := items[0].(map[string]any)
	assert.Equal(t, "m-margherita", first["menu_item_id"])
	assert.Equal(t, "Pizza Margherita", first["menu_item_name"])
	assert.EqualValues(t, 2, first["quantity"])
	assert.EqualValues(t, 1100, first["unit_price_cents"])

	content := body["content"].(string)
	assert.Contains(t, content, "Voici ce que je te propose")
	assert.Contains(t, content, "Total : 27.50€")
	assert.Contains(t, content, "Je confirme ?")
	assert.NotEmpty(t, body["signature"])

	s.Down.mu.Lock()
	defer s.Down.mu.Unlock()
	assert.Equal(t, []string{"203.0.113.7"}, s.Down.suggestXFF, "the edge's client IP is forwarded for address lookups")
	assert.Equal(t, []string{"12 rue des Lilas 69001 Lyon"}, s.Down.quoteQuery)
}

func TestProposalRejectedWhenTheModelInventsOrMisquotes(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown dish":       orderArgs("", "12 rue des Lilas, 69001 Lyon", item("Burger Truffe", 1)),
		"unavailable dish":   orderArgs("", "12 rue des Lilas, 69001 Lyon", item("Tiramisu", 1)),
		"quantity zero":      orderArgs("", "12 rue des Lilas, 69001 Lyon", item("Cola", 0)),
		"quantity too big":   orderArgs("", "12 rue des Lilas, 69001 Lyon", item("Cola", 21)),
		"no items":           orderArgs("", "12 rue des Lilas, 69001 Lyon"),
		"no address":         orderArgs("", "", item("Cola", 1)),
		"incomplete address": orderArgs("", "chez moi", item("Cola", 1)),
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			s := start(t, modelCalling(t, args), stackOpts{})
			r := s.chat(t, token(t, "c"), restoID, user("Un cola s'il vous plaît"))
			require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
			body := r.json(t)
			assert.NotContains(t, body, "proposal", "nothing is proposed")
			assert.NotEmpty(t, body["content"])
		})
	}

	t.Run("unparsable arguments", func(t *testing.T) {
		llm := newFakeLLM(t, func(int, llmCall) (int, any) {
			return 200, map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"tool_calls": []any{map[string]any{"id": "c", "type": "function", "function": map[string]any{"name": "propose_order", "arguments": "{oops"}}},
			}}}}
		})
		s := start(t, llm, stackOpts{})
		r := s.chat(t, token(t, "c"), restoID, user("Un cola"))
		require.Equal(t, http.StatusOK, r.Status)
		assert.NotContains(t, r.json(t), "proposal")
	})
}

func TestProposalRefusedByTheRestaurant(t *testing.T) {
	refusal := func(w http.ResponseWriter) {
		writeJSON(w, map[string]any{"canOrder": false, "refusal": "OUTOFZONE", "deliveryFeeCents": 0})
	}
	cases := map[string]func(http.ResponseWriter){
		"out of zone": refusal,
		"closed": func(w http.ResponseWriter) {
			writeJSON(w, map[string]any{"canOrder": false, "refusal": "CLOSED"})
		},
		"minimum not reached": func(w http.ResponseWriter) {
			writeJSON(w, map[string]any{"canOrder": true, "minimumOrderCents": 5000, "deliveryFeeCents": 300, "estimatedDeliveryMinutes": 30})
		},
		"franchise down": func(w http.ResponseWriter) { http.Error(w, "boom", http.StatusInternalServerError) },
	}
	for name, quote := range cases {
		t.Run(name, func(t *testing.T) {
			d, dcfg := newDownstream(t)
			d.quote = quote
			s := start(t, modelCalling(t, orderArgs("", "12 rue des Lilas, 69001 Lyon", item("Cola", 1))), stackOpts{down: d, downCfg: &dcfg})
			r := s.chat(t, token(t, "c"), restoID, user("Un cola"))
			require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
			body := r.json(t)
			assert.NotContains(t, body, "proposal")
			assert.NotEmpty(t, body["content"])
		})
	}
}

func TestProposalWithoutSavedCardNeedsCard(t *testing.T) {
	d, dcfg := newDownstream(t)
	d.payments = func(w http.ResponseWriter) { writeJSON(w, []map[string]any{}) }
	s := start(t, modelCalling(t, orderArgs("", "12 rue des Lilas, 69001 Lyon", item("Cola", 1))), stackOpts{down: d, downCfg: &dcfg})
	r := s.chat(t, token(t, "c"), restoID, user("Un cola"))
	require.Equal(t, http.StatusOK, r.Status)
	p := r.json(t)["proposal"].(map[string]any)
	assert.Equal(t, true, p["needs_card"])
	assert.NotContains(t, p, "payment_method")
	assert.Contains(t, r.json(t)["content"], "par carte, dans le panier")
}

func TestProposalAcrossRestaurants(t *testing.T) {
	t.Run("the customer's chosen restaurant is resolved", func(t *testing.T) {
		s := start(t, modelCalling(t, orderArgs("Sushi Lyon", "12 rue des Lilas, 69001 Lyon", item("Cola", 1))), stackOpts{})
		r := s.chat(t, token(t, "c"), "", user("Un cola chez Sushi Lyon, chez moi"))
		require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
		p := r.json(t)["proposal"].(map[string]any)
		assert.Equal(t, restoID2, p["restaurant_id"])
		assert.Equal(t, "Sushi Lyon", p["restaurant_name"])
		assert.EqualValues(t, 250, p["total_amount_cents"])
	})
	t.Run("an unknown restaurant gets the list of choices", func(t *testing.T) {
		s := start(t, modelCalling(t, orderArgs("Pizza Fantôme", "12 rue des Lilas, 69001 Lyon", item("Cola", 1))), stackOpts{})
		r := s.chat(t, token(t, "c"), "", user("Un cola"))
		require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
		body := r.json(t)
		assert.NotContains(t, body, "proposal")
		assert.Len(t, body["choices"], 2)
	})
}

func TestStaffGetsNoOrderingTool(t *testing.T) {
	llm := newFakeLLM(t, alwaysText("Voici comment gérer votre restaurant."))
	s := start(t, llm, stackOpts{})
	r := s.chat(t, token(t, "staff-1", "manager"), restoID, user("Comment gérer mes commandes ?"))
	require.Equal(t, http.StatusOK, r.Status, string(r.Raw))
	require.Equal(t, 1, llm.count())
	assert.Empty(t, llm.call(0).Tools)
	s.Down.mu.Lock()
	defer s.Down.mu.Unlock()
	assert.Empty(t, s.Down.orderAuth, "a staff member's chat never loads customer orders")
}
