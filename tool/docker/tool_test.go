package docker

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCommandPolicy(t *testing.T) {
	_, err := NewTool("test", "local")
	require.ErrorIs(t, err, ErrCommandDenied)
	_, err = NewTool("test", "local", WithAllowedCommands(nil))
	require.ErrorIs(t, err, ErrEmptyCommand)
	allowed := []string{"echo", "hello world"}
	tool, err := NewTool("test", "local", WithAllowedCommands(allowed))
	require.NoError(t, err)
	defer tool.Close()
	allowed[1] = "changed"
	require.Equal(t, []string{"echo", "hello world"}, tool.opts.AllowedCommands[0])
	for _, input := range []string{`{"command":["echo","changed"]}`, `{"command":["echo","hello","world"]}`, `{"command":["echo","hello world","extra"]}`, `{"command":["echo"]}`} {
		_, err = tool.Call(t.Context(), input)
		require.ErrorIs(t, err, ErrCommandDenied)
	}
}
