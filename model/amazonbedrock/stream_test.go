package amazonbedrock

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/hupe1980/agentmesh/model"
	"github.com/stretchr/testify/require"
)

type eventReader chan types.ConverseStreamOutput

func (r eventReader) Events() <-chan types.ConverseStreamOutput { return r }
func (r eventReader) Close() error                              { return nil }
func (r eventReader) Err() error                                { return nil }

func TestStreamTermination(t *testing.T) {
	for _, mode := range []string{"complete", "early-exit", "truncated", "missing-stop"} {
		t.Run(mode, func(t *testing.T) {
			reader := make(eventReader, 2)
			reader <- &types.ConverseStreamOutputMemberContentBlockDelta{Value: types.ContentBlockDeltaEvent{Delta: &types.ContentBlockDeltaMemberText{Value: "preview"}}}
			if mode != "missing-stop" {
				reason := types.StopReasonEndTurn
				if mode == "truncated" {
					reason = types.StopReasonMaxTokens
				}
				reader <- &types.ConverseStreamOutputMemberMessageStop{Value: types.MessageStopEvent{StopReason: reason}}
			}
			close(reader)
			stream := bedrockruntime.NewConverseStreamEventStream(func(s *bedrockruntime.ConverseStreamEventStream) { s.Reader = reader })
			defer stream.Close()
			var events int
			mdl := new(Model)
			yield := func(resp *model.Response, err error) bool {
				events++
				if events == 1 {
					require.NoError(t, err)
					require.True(t, resp.Partial)
					return mode != "early-exit"
				}
				if mode == "complete" {
					require.NoError(t, err)
					require.False(t, resp.Partial)
					require.Equal(t, "preview", resp.Message.String())
				} else {
					require.ErrorIs(t, err, model.ErrNoResponse)
					require.Nil(t, resp)
				}
				return true
			}
			mdl.readStream(t.Context(), stream, yield)
			if mode == "early-exit" {
				require.Equal(t, 1, events)
			} else {
				require.Equal(t, 2, events)
			}
		})
	}
}
