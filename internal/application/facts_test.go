package application

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"goodfood/assistant-service/internal/domain"
)

func TestOrderStatusLabel(t *testing.T) {
	assert.Equal(t, "DELIVERED — livrée", orderStatusLabel("DELIVERED"))
	assert.Equal(t, "MYSTERY", orderStatusLabel("MYSTERY"), "unknown statuses are shown as is")
}

func TestShortID(t *testing.T) {
	assert.Equal(t, "12345678", shortID("1234567890abcdef"))
	assert.Equal(t, "abc", shortID("abc"))
	assert.Equal(t, "12345678", shortID("12345678"))
}

func TestFindMenuItem(t *testing.T) {
	menu := []domain.MenuItemSummary{
		{ID: "1", Name: "Pizza Margherita", Available: true},
		{ID: "2", Name: "Tiramisu", Available: false},
		{ID: "3", Name: "Burger", Available: true},
	}
	assert.Equal(t, "3", findMenuItem(menu, "  BURGER ").ID, "exact match, case-insensitive")
	assert.Equal(t, "1", findMenuItem(menu, "margherita").ID, "name contains the needle")
	assert.Equal(t, "3", findMenuItem(menu, "le burger maison").ID, "needle contains the name")
	assert.Nil(t, findMenuItem(menu, "tiramisu"), "unavailable items are never matched")
	assert.Nil(t, findMenuItem(menu, "sushi"))
	assert.Nil(t, findMenuItem(menu, "   "))
}
