package amazonbedrock

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockagentruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockagentruntime/types"
	"github.com/hupe1980/agentmesh/retrieval"

	"github.com/stretchr/testify/require"
)

type mockBedrockAgentRuntimeClient struct {
	outputs []*bedrockagentruntime.RetrieveOutput
	err     error
	calls   []*bedrockagentruntime.RetrieveInput
}

func (m *mockBedrockAgentRuntimeClient) Retrieve(
	ctx context.Context,
	input *bedrockagentruntime.RetrieveInput,
	optFns ...func(*bedrockagentruntime.Options),
) (*bedrockagentruntime.RetrieveOutput, error) {
	m.calls = append(m.calls, input)

	if m.err != nil {
		return nil, m.err
	}

	if len(m.outputs) == 0 {
		return &bedrockagentruntime.RetrieveOutput{}, nil
	}

	output := m.outputs[0]
	m.outputs = m.outputs[1:]

	return output, nil
}

func TestRetriever_Retrieve(t *testing.T) {
	retrieveErr := errors.New("retrieve error")

	tests := []struct {
		name          string
		client        *mockBedrockAgentRuntimeClient
		query         string
		expectedDocs  []retrieval.Document
		expectedErr   error
		expectKBID    string
		expectTrimmed string
	}{
		{
			name: "retrieve success",
			client: &mockBedrockAgentRuntimeClient{
				outputs: []*bedrockagentruntime.RetrieveOutput{
					{
						RetrievalResults: []types.KnowledgeBaseRetrievalResult{
							{
								Content: &types.RetrievalResultContent{
									Text: aws.String("Content 1"),
								},
								Location: &types.RetrievalResultLocation{
									Type: types.RetrievalResultLocationTypeS3,
									S3Location: &types.RetrievalResultS3Location{
										Uri: aws.String("URI 1"),
									},
								},
								Score: aws.Float64(0.9),
							},
							{
								Content: &types.RetrievalResultContent{
									Text: aws.String("Content 2"),
								},
								Location: &types.RetrievalResultLocation{
									Type: types.RetrievalResultLocationTypeS3,
									S3Location: &types.RetrievalResultS3Location{
										Uri: aws.String("URI 2"),
									},
								},
								Score: aws.Float64(0.8),
							},
						},
					},
				},
			},
			query: "  query  ",
			expectedDocs: []retrieval.Document{
				{
					PageContent: "Content 1",
					Score:       0.9,
					Metadata: map[string]any{
						"location": "URI 1",
					},
				},
				{
					PageContent: "Content 2",
					Score:       0.8,
					Metadata: map[string]any{
						"location": "URI 2",
					},
				},
			},
			expectedErr:   nil,
			expectKBID:    "knowledge-base-id",
			expectTrimmed: "query",
		},
		{
			name: "retrieve error",
			client: &mockBedrockAgentRuntimeClient{
				err: retrieveErr,
			},
			query:        "query",
			expectedDocs: nil,
			expectedErr:  retrieveErr,
			expectKBID:   "knowledge-base-id",
		},
		{
			name: "no results",
			client: &mockBedrockAgentRuntimeClient{
				outputs: []*bedrockagentruntime.RetrieveOutput{
					{
						RetrievalResults: []types.KnowledgeBaseRetrievalResult{},
					},
				},
			},
			query:        "query",
			expectedDocs: []retrieval.Document{},
			expectedErr:  nil,
			expectKBID:   "knowledge-base-id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRetriever(tt.client, "knowledge-base-id")

			docs, err := r.Retrieve(context.Background(), tt.query)

			if tt.expectedErr != nil {
				require.ErrorIs(t, err, tt.expectedErr)
				require.Nil(t, docs)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.expectedDocs, docs)
			}

			require.NotEmpty(t, tt.client.calls)
			firstCall := tt.client.calls[0]
			require.NotNil(t, firstCall)
			require.NotNil(t, firstCall.KnowledgeBaseId)
			require.Equal(t, tt.expectKBID, aws.ToString(firstCall.KnowledgeBaseId))

			if tt.expectTrimmed != "" {
				require.NotNil(t, firstCall.RetrievalQuery)
				require.NotNil(t, firstCall.RetrievalQuery.Text)
				require.Equal(t, tt.expectTrimmed, aws.ToString(firstCall.RetrievalQuery.Text))
			}
		})
	}
}

func TestBedrockLocations(t *testing.T) {
	text := &types.RetrievalResultContent{Text: aws.String("text")}
	client := &mockBedrockAgentRuntimeClient{outputs: []*bedrockagentruntime.RetrieveOutput{
		{NextToken: aws.String("page-2")},
		{RetrievalResults: []types.KnowledgeBaseRetrievalResult{
			{Content: text, Location: &types.RetrievalResultLocation{
				Type:        types.RetrievalResultLocationTypeWeb,
				WebLocation: &types.RetrievalResultWebLocation{Url: aws.String("https://example.org/")},
			}},
			{Content: text, Location: &types.RetrievalResultLocation{
				Type:       types.RetrievalResultLocationTypeS3,
				S3Location: &types.RetrievalResultS3Location{Uri: aws.String("s3://bucket/doc")},
			}},
			{Content: text},
			{Content: text, Location: &types.RetrievalResultLocation{Type: types.RetrievalResultLocationTypeS3}},
			{Content: nil},
			{Content: &types.RetrievalResultContent{Type: types.RetrievalResultContentTypeImage, Text: aws.String("skip")}},
			{Content: &types.RetrievalResultContent{Text: aws.String("  ")}},
		}},
	}}
	got, err := NewRetriever(client, "kb").Retrieve(t.Context(), "query")
	require.NoError(t, err)
	require.Equal(t, []retrieval.Document{
		{PageContent: "text", Metadata: map[string]any{"location": "https://example.org/"}},
		{PageContent: "text", Metadata: map[string]any{"location": "s3://bucket/doc"}},
		{PageContent: "text"},
		{PageContent: "text"},
	}, got)
	require.Len(t, client.calls, 2)
	require.Equal(t, "page-2", aws.ToString(client.calls[1].NextToken))

	for name, last := range map[string]*bedrockagentruntime.RetrieveOutput{
		"missing page":     nil,
		"repeated token":   {NextToken: aws.String("token")},
		"non-finite score": {RetrievalResults: []types.KnowledgeBaseRetrievalResult{{Content: text, Score: aws.Float64(math.NaN())}}},
	} {
		t.Run(name, func(t *testing.T) {
			client := &mockBedrockAgentRuntimeClient{outputs: []*bedrockagentruntime.RetrieveOutput{
				{RetrievalResults: []types.KnowledgeBaseRetrievalResult{{Content: text}}, NextToken: aws.String("token")},
				last,
			}}
			got, err := NewRetriever(client, "kb").Retrieve(t.Context(), "query")
			require.Error(t, err)
			require.Nil(t, got)
			require.Len(t, client.calls, 2)
		})
	}
	client.err = errors.New("provider error")
	got, err = NewRetriever(client, "kb").Retrieve(t.Context(), "query")
	require.ErrorIs(t, err, client.err)
	require.Nil(t, got)
}
