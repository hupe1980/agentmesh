package message_test

import (
	"encoding/json"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

func TestAttachmentAndResponseRoundTrip(t *testing.T) {
	const id int64 = 9007199254740993
	data := map[string]any{"items": [1][]int64{{id}}}
	raw := []byte{0, 255}
	m := message.NewHumanMessage(message.Parts{
		&message.FilePart{File: &message.FileURI{URI: "file:///label"}},
		message.FilePart{File: &message.FileRawBytes{Bytes: raw}},
		message.FilePart{File: &message.FilePath{Path: "label"}},
		message.FilePart{File: &message.FileBase64{Base64: "AP8="}},
		message.FunctionResponsePart{FunctionResponse: &message.FunctionResponse{Name: "ship", Response: data}},
	}, message.WithMetadata(data))
	data["items"].([1][]int64)[0][0] = 42
	raw[0] = 1
	wire, err := message.MarshalMessage(m.Clone())
	require.NoError(t, err)
	restored, err := message.UnmarshalMessage(wire)
	require.NoError(t, err)
	parts := restored.Parts()
	require.Len(t, parts, 5)
	for i, want := range []message.FilePartContent{message.FileURI{URI: "file:///label"}, message.FileRawBytes{Bytes: []byte{0, 255}}, message.FilePath{Path: "label"}, message.FileBase64{Base64: "AP8="}} {
		require.Equal(t, want, parts[i].(message.FilePart).File)
	}
	want := map[string]any{"items": []any{[]any{json.Number("9007199254740993")}}}
	require.Equal(t, want, parts[4].(message.FunctionResponsePart).FunctionResponse.Response)
	require.Equal(t, want, message.ToSerializable(restored).Metadata)
}

func TestMalformedPartsRejected(t *testing.T) {
	for _, part := range []string{`{"kind":"future"}`, `{"kind":"text","data":{}}`, `{"kind":"file","data":{"file_type":"uri"}}`, `{"kind":"file","data":{"file_type":"raw","bytes":"!"}}`} {
		_, err := message.UnmarshalMessage([]byte(`{"type":"human","parts":[` + part + `]}`))
		require.Error(t, err)
	}
	_, err := message.MarshalMessage(message.NewHumanMessage(message.Parts{message.FilePart{}}))
	require.Error(t, err)
	cycle := map[string]any{}
	cycle["self"] = cycle
	_, err = message.MarshalMessage(message.NewHumanMessage(message.Parts{message.DataPart{Data: cycle}}))
	require.Error(t, err)
}
