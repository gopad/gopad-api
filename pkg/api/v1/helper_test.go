package v1

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFromPtr(t *testing.T) {
	value := "set"

	require.Equal(t, "set", FromPtr(&value))
	require.Empty(t, FromPtr[string](nil))
	require.Zero(t, FromPtr[int](nil))
	require.Nil(t, FromPtr[[]string](nil))
}
