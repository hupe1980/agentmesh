package amazonbedrock

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockagentruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockagentruntime/types"
	"github.com/hupe1980/agentmesh/retrieval"
)

// Client is an interface representing the Bedrock Agent Runtime client.
type Client interface {
	Retrieve(
		context.Context,
		*bedrockagentruntime.RetrieveInput,
		...func(*bedrockagentruntime.Options),
	) (*bedrockagentruntime.RetrieveOutput, error)
}

// Options defines the configuration options for the retriever.
type Options struct {
	// RetrievalConfiguration provides search parameters for retrieving from knowledge base.
	RetrievalConfiguration types.KnowledgeBaseRetrievalConfiguration
}

// Retriever queries an Amazon Bedrock knowledge base and converts the response
// into AgentMesh retrieval documents.
type Retriever struct {
	client          Client
	knowledgeBaseID string
	opts            Options
}

// NewRetriever creates a new Retriever instance with the given options.
func NewRetriever(client Client, knowledgeBaseID string, optFns ...func(o *Options)) *Retriever {
	opts := Options{
		RetrievalConfiguration: types.KnowledgeBaseRetrievalConfiguration{
			VectorSearchConfiguration: &types.KnowledgeBaseVectorSearchConfiguration{
				NumberOfResults: aws.Int32(3),
			},
		},
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	return &Retriever{
		client:          client,
		knowledgeBaseID: knowledgeBaseID,
		opts:            opts,
	}
}

// Retrieve returns text passages, skipping empty and non-text results.
// An explicit S3 URI or web URL is available as "location" metadata.
func (r *Retriever) Retrieve(ctx context.Context, query string) ([]retrieval.Document, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("empty amazonbedrock query string")
	}

	docs := []retrieval.Document{}
	seen := map[string]bool{}
	var token *string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := r.client.Retrieve(ctx, &bedrockagentruntime.RetrieveInput{
			KnowledgeBaseId:        aws.String(r.knowledgeBaseID),
			RetrievalQuery:         &types.KnowledgeBaseQuery{Text: aws.String(query)},
			RetrievalConfiguration: &r.opts.RetrievalConfiguration,
			NextToken:              token,
		})
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if page == nil {
			return nil, errors.New("amazonbedrock: missing retrieval page")
		}
		docs, err = appendText(docs, page.RetrievalResults)
		if err != nil {
			return nil, err
		}
		token = page.NextToken
		if token == nil || *token == "" {
			return docs, nil
		}
		if seen[*token] {
			return nil, errors.New("amazonbedrock: repeated retrieval page token")
		}
		seen[*token] = true
	}
}

func appendText(docs []retrieval.Document, results []types.KnowledgeBaseRetrievalResult) ([]retrieval.Document, error) {
	for _, result := range results {
		c := result.Content
		if c == nil || (c.Type != "" && c.Type != types.RetrievalResultContentTypeText) {
			continue
		}
		text := aws.ToString(c.Text)
		if strings.TrimSpace(text) == "" {
			continue
		}
		score := aws.ToFloat64(result.Score)
		if math.IsNaN(score) || math.IsInf(score, 0) {
			return nil, errors.New("amazonbedrock: non-finite score")
		}
		doc := retrieval.Document{PageContent: text, Score: score}
		if uri := locationURI(result.Location); uri != "" {
			doc.Metadata = map[string]any{"location": uri}
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func locationURI(loc *types.RetrievalResultLocation) string {
	if loc != nil {
		switch {
		case loc.Type == types.RetrievalResultLocationTypeS3 && loc.S3Location != nil:
			return aws.ToString(loc.S3Location.Uri)
		case loc.Type == types.RetrievalResultLocationTypeWeb && loc.WebLocation != nil:
			return aws.ToString(loc.WebLocation.Url)
		}
	}
	return ""
}

// Ensure Retriever implements retrieval.Retriever interface
var _ retrieval.Retriever = (*Retriever)(nil)
