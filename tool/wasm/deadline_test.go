package wasm

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

type blockedRuntime struct {
	wazero.Runtime
	err error
}

// A guest can expire before execute. Its runtime error need not wrap ctx.Err().
func (r blockedRuntime) InstantiateModule(ctx context.Context, _ wazero.CompiledModule, _ wazero.ModuleConfig) (api.Module, error) {
	<-ctx.Done()
	return nil, r.err
}

func TestGuestStartupDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("module closed during startup")
		w := &WASMTool{policy: DefaultSandboxPolicy(), runtimeOpts: &RuntimeOptions{}, runtime: blockedRuntime{err: cause}}
		result, err := w.Call(t.Context(), "{}")
		require.Nil(t, result)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.ErrorIs(t, err, cause)
		require.NoError(t, t.Context().Err())
	})
}
