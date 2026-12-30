package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConversationExample(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, run(t.Context(), &out))
	require.Equal(t, "first → I'll remember that.\nfirst → Your name is Alice.\nsecond → I don't know your name yet.\n", out.String())
}
