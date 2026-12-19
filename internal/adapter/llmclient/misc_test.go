package llmclient

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"goodfood/assistant-service/internal/domain"
)

func TestNew_FakeWithoutBaseURLRealClientOtherwise(t *testing.T) {
	assert.IsType(t, &FakeProvider{}, New("", "", ""))
	c, ok := New("http://localhost:11434/v1/", "k", "m").(*Client)
	assert.True(t, ok)
	assert.Equal(t, "http://localhost:11434/v1", c.baseURL, "trailing slash trimmed")
	assert.Equal(t, "m", c.model)
}

func TestRequiredKeys(t *testing.T) {
	assert.Equal(t, []string{"a", "b"}, requiredKeys(domain.ToolDefinition{Parameters: map[string]any{"required": []string{"a", "b"}}}))
	assert.Equal(t, []string{"a"}, requiredKeys(domain.ToolDefinition{Parameters: map[string]any{"required": []any{"a", 3}}}))
	assert.Empty(t, requiredKeys(domain.ToolDefinition{Parameters: map[string]any{}}))
}

func TestJSONType(t *testing.T) {
	assert.Equal(t, "string", jsonType("x"))
	assert.Equal(t, "array", jsonType([]any{}))
	assert.Equal(t, "object", jsonType(map[string]any{}))
	assert.Equal(t, "boolean", jsonType(true))
	assert.Equal(t, "number", jsonType(1.5))
	assert.Equal(t, "", jsonType(nil))
}

func TestBalancedArguments(t *testing.T) {
	got, ok := balancedArguments(`{"a":"x)y","b":[1,2]}) trailing`)
	assert.True(t, ok)
	assert.Equal(t, `{"a":"x)y","b":[1,2]}`, got)
	_, ok = balancedArguments(`{"a":1`)
	assert.False(t, ok, "unterminated call")
	got, ok = balancedArguments(`{"q":"a\"b"})`)
	assert.True(t, ok)
	assert.Equal(t, `{"q":"a\"b"}`, got)
}
