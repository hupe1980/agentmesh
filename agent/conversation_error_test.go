package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

func TestConversationStorePrivacy(t *testing.T) {
	for _, session := range []string{"private-A", "private-B"} {
		t.Run(session, func(t *testing.T) {
			t.Parallel()
			e := &ConversationStoreError{cause: errors.New("private cause"), turn: []message.Message{message.NewHumanMessageFromText(session), message.NewAIMessageFromText("private answer")}}
			data, err := json.Marshal(e)
			require.NoError(t, err)
			require.NotContains(t, fmt.Sprintf("%v %+v %#v %q %s", e, e, e, e, data), "private")
			var wg sync.WaitGroup
			for range 20 {
				wg.Go(func() {
					a := e.Turn()
					if a[0].String() != session {
						t.Error("wrong session")
					}
					a[0] = nil
				})
			}
			wg.Wait()
		})
	}
}
