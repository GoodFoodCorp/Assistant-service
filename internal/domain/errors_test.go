package domain

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorConstructors(t *testing.T) {
	cases := []struct {
		err  *Error
		code ErrorCode
	}{
		{NewValidationError("m"), ErrCodeValidation},
		{NewForbiddenError("m"), ErrCodeForbidden},
		{NewUpstreamError("m"), ErrCodeUpstream},
	}
	for _, c := range cases {
		assert.Equal(t, c.code, c.err.Code)
		assert.Equal(t, "m", c.err.Message)
		assert.Equal(t, string(c.code)+": m", c.err.Error())
		var target *Error
		assert.True(t, errors.As(error(c.err), &target))
	}
}
