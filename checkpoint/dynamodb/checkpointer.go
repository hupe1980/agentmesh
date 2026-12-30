package dynamodb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/hupe1980/agentmesh/checkpoint"
)

// Client abstracts AWS DynamoDB operations for easier testing and flexibility.
type Client interface {
	Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
	CreateTable(ctx context.Context, params *dynamodb.CreateTableInput, optFns ...func(*dynamodb.Options)) (*dynamodb.CreateTableOutput, error)
	PutItem(ctx context.Context, params *dynamodb.PutItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, params *dynamodb.GetItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	Query(ctx context.Context, params *dynamodb.QueryInput, optFns ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	DeleteItem(ctx context.Context, params *dynamodb.DeleteItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

// Ensure *dynamodb.Client from AWS SDK implements our Client interface
var _ Client = (*dynamodb.Client)(nil)

// Checkpointer implements checkpoint.Checkpointer using AWS DynamoDB.
type Checkpointer struct {
	client    Client
	tableName string
}

// Option configures Checkpointer.
type Option func(*Checkpointer)

// WithTableName sets a custom table name (default: "agentmesh-checkpoints").
func WithTableName(name string) Option {
	return func(c *Checkpointer) {
		c.tableName = name
	}
}

// checkpointItem represents the DynamoDB item structure.
// Note: Message history is stored in the State field via MessagesKey, not as a separate Messages field.
type checkpointItem struct {
	RunID     string `dynamodbav:"run_id"`
	Superstep int64  `dynamodbav:"superstep"`
	Payload   []byte `dynamodbav:"payload"`
	Pending   bool   `dynamodbav:"pending"`
}

// NewCheckpointer creates a new DynamoDB-based checkpointer.
// It does NOT automatically create the table - you must create it manually or use CreateTable.
//
// Example:
//
//	cfg, _ := config.LoadDefaultConfig(ctx)
//	client := dynamodb.NewFromConfig(cfg)
//	checkpointer := dynamodb.NewCheckpointer(client)
func NewCheckpointer(client Client, opts ...Option) *Checkpointer {
	c := &Checkpointer{
		client:    client,
		tableName: "agentmesh-checkpoints",
	}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

// CreateTable creates the DynamoDB table with the required schema.
// This is a convenience method - you can also create the table manually.
//
// Schema:
//   - Partition Key: run_id (String)
//   - Sort Key: superstep (Number)
//   - Billing Mode: PAY_PER_REQUEST (on-demand)
func (c *Checkpointer) CreateTable(ctx context.Context) error {
	_, err := c.client.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName: aws.String(c.tableName),
		AttributeDefinitions: []types.AttributeDefinition{
			{
				AttributeName: aws.String("run_id"),
				AttributeType: types.ScalarAttributeTypeS,
			},
			{
				AttributeName: aws.String("superstep"),
				AttributeType: types.ScalarAttributeTypeN,
			},
		},
		KeySchema: []types.KeySchemaElement{
			{
				AttributeName: aws.String("run_id"),
				KeyType:       types.KeyTypeHash, // Partition key
			},
			{
				AttributeName: aws.String("superstep"),
				KeyType:       types.KeyTypeRange, // Sort key
			},
		},
		BillingMode: types.BillingModePayPerRequest,
	})

	if err != nil {
		return fmt.Errorf("failed to create table: %w", err)
	}

	return nil
}

// Save persists a checkpoint to DynamoDB.
func (c *Checkpointer) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cp.ValidateIdentity(); err != nil {
		return err
	}

	// Serialize complex fields to JSON
	data, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("encode checkpoint: %w", err)
	}
	if err := checkItemSize(cp.RunID, data); err != nil {
		return err
	}
	item := checkpointItem{RunID: cp.RunID, Superstep: cp.Superstep, Payload: data, Pending: cp.HasPendingApprovals()}
	av, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("failed to marshal item: %w", err)
	}

	_, err = c.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(c.tableName),
		Item:      av,
	})

	if err != nil {
		return fmt.Errorf("failed to save checkpoint: %w", err)
	}

	return nil
}

// Load retrieves the most recent checkpoint for a run ID.
func (c *Checkpointer) Load(ctx context.Context, runID string) (*checkpoint.Checkpoint, error) {
	if err := checkpoint.ValidateRunID(runID); err != nil {
		return nil, err
	}

	// Query for all checkpoints with this runID, sorted by superstep descending
	result, err := c.query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(c.tableName),
		KeyConditionExpression: aws.String("run_id = :run_id"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			runParam: &types.AttributeValueMemberS{Value: runID},
		},
		ScanIndexForward: aws.Bool(false), // Descending order
		Limit:            aws.Int32(1),    // Only get the most recent
	})

	if err != nil {
		return nil, fmt.Errorf("failed to query checkpoint: %w", err)
	}

	if len(result) == 0 {
		return nil, nil // No checkpoint found
	}

	return unmarshalCheckpoint(result[0], runID)
}

// List returns all checkpoints for a run ID, ordered by superstep (newest first).
func (c *Checkpointer) List(ctx context.Context, runID string) ([]*checkpoint.Checkpoint, error) {
	if err := checkpoint.ValidateRunID(runID); err != nil {
		return nil, err
	}

	result, err := c.query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(c.tableName),
		KeyConditionExpression: aws.String("run_id = :run_id"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			runParam: &types.AttributeValueMemberS{Value: runID},
		},
		ScanIndexForward: aws.Bool(false), // Descending order
	})

	if err != nil {
		return nil, fmt.Errorf("failed to list checkpoints: %w", err)
	}

	checkpoints := make([]*checkpoint.Checkpoint, 0, len(result))
	for _, item := range result {
		cp, err := unmarshalCheckpoint(item, runID)
		if err != nil {
			return nil, err
		}
		checkpoints = append(checkpoints, cp)
	}

	return checkpoints, nil
}

// Delete removes all checkpoints for a run ID.
func (c *Checkpointer) Delete(ctx context.Context, runID string) error {
	if err := checkpoint.ValidateRunID(runID); err != nil {
		return err
	}

	// First, query to get all items to delete
	result, err := c.query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(c.tableName),
		KeyConditionExpression: aws.String("run_id = :run_id"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			runParam: &types.AttributeValueMemberS{Value: runID},
		},
		ScanIndexForward:     aws.Bool(true),
		ProjectionExpression: aws.String("run_id, superstep"),
	})

	if err != nil {
		return fmt.Errorf("failed to query checkpoints: %w", err)
	}

	if len(result) == 0 {
		return &checkpoint.RunNotFoundError{RunID: runID}
	}

	// Delete in ascending numeric sort-key order so a failed deletion cannot
	// expose an older pause as the head. The caller serializes writers.
	for _, item := range result {
		key, ok := item["run_id"].(*types.AttributeValueMemberS)
		if !ok || key.Value != runID {
			return errors.New("unexpected run in deletion query")
		}
		_, err := c.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
			TableName: aws.String(c.tableName),
			Key:       item,
		})
		if err != nil {
			return fmt.Errorf("failed to delete checkpoint: %w", err)
		}
	}

	return nil
}

// LoadAtSuperstep retrieves a checkpoint at a specific superstep.
func (c *Checkpointer) LoadAtSuperstep(ctx context.Context, runID string, superstep int64) (*checkpoint.Checkpoint, error) {
	if err := checkpoint.ValidatePosition(runID, superstep); err != nil {
		return nil, err
	}

	result, err := c.client.GetItem(ctx, &dynamodb.GetItemInput{ConsistentRead: aws.Bool(true),
		TableName: aws.String(c.tableName),
		Key: map[string]types.AttributeValue{
			"run_id":    &types.AttributeValueMemberS{Value: runID},
			"superstep": &types.AttributeValueMemberN{Value: fmt.Sprintf("%d", superstep)},
		},
	})

	if err != nil {
		return nil, fmt.Errorf("failed to get checkpoint: %w", err)
	}

	if result.Item == nil {
		return nil, nil // No checkpoint found at this superstep
	}

	cp, err := unmarshalCheckpoint(result.Item, runID)
	if err == nil && cp.Superstep != superstep {
		return nil, errors.New("unexpected checkpoint step")
	}
	return cp, err
}

// unmarshalCheckpoint converts a DynamoDB item to a Checkpoint.
func unmarshalCheckpoint(item map[string]types.AttributeValue, id string) (*checkpoint.Checkpoint, error) {
	var dbItem checkpointItem
	if err := attributevalue.UnmarshalMap(item, &dbItem); err != nil {
		return nil, fmt.Errorf("failed to unmarshal item: %w", err)
	}

	cp := &checkpoint.Checkpoint{}
	if err := json.Unmarshal(dbItem.Payload, cp); err != nil {
		return nil, fmt.Errorf("decode checkpoint: %w", err)
	}
	if cp.RunID != id || cp.RunID != dbItem.RunID || cp.Superstep != dbItem.Superstep {
		return nil, fmt.Errorf("checkpoint identity mismatch")
	}
	if err := cp.ValidateIdentity(); err != nil {
		return nil, err
	}
	return cp, nil
}

// Close is a no-op for DynamoDB (no connection to close).
func (c *Checkpointer) Close() error {
	return nil
}

// ListPendingApprovals scans all pages and keeps the greatest step per run.
// This is an administrative read. A scan is not an atomic snapshot across runs.
func (c *Checkpointer) ListPendingApprovals(ctx context.Context) ([]*checkpoint.Checkpoint, error) {
	in := &dynamodb.ScanInput{TableName: aws.String(c.tableName), ConsistentRead: aws.Bool(true),
		ProjectionExpression: aws.String("run_id,superstep,#p"), ExpressionAttributeNames: map[string]string{"#p": "pending"}}
	latest := map[string]checkpointItem{}
	for {
		page, err := c.client.Scan(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list approval queue: %w", err)
		}
		for _, item := range page.Items {
			var head checkpointItem
			if err := attributevalue.UnmarshalMap(item, &head); err != nil {
				return nil, err
			}
			if err := checkpoint.ValidatePosition(head.RunID, head.Superstep); err != nil {
				return nil, err
			}
			if prev, ok := latest[head.RunID]; !ok || head.Superstep > prev.Superstep {
				latest[head.RunID] = head
			}
		}
		if len(page.LastEvaluatedKey) == 0 {
			break
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
	var queue []*checkpoint.Checkpoint
	for id, head := range latest {
		if !head.Pending {
			continue
		}
		// Recheck the latest snapshot because the run may have advanced during the scan.
		cp, err := c.Load(ctx, id)
		if err != nil {
			return nil, err
		}
		if cp != nil && cp.HasPendingApprovals() {
			queue = append(queue, cp)
		}
	}
	checkpoint.SortPendingApprovals(queue)
	return queue, nil
}

// GetApprovalHistory returns the approval history for a specific run.
func (c *Checkpointer) GetApprovalHistory(ctx context.Context, runID string) ([]checkpoint.ApprovalRecord, error) {
	// Query all checkpoints for this run
	return checkpoint.History(c.List(ctx, runID))
}

func (c *Checkpointer) query(ctx context.Context, in *dynamodb.QueryInput) ([]map[string]types.AttributeValue, error) {
	in.ConsistentRead = aws.Bool(true)
	var items []map[string]types.AttributeValue
	for {
		page, err := c.client.Query(ctx, in)
		if err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if len(page.LastEvaluatedKey) == 0 || (in.Limit != nil && len(items) >= int(*in.Limit)) {
			return items, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

const runParam = ":run_id"

// CheckSize bounds the complete item without contacting DynamoDB.
func (c *Checkpointer) CheckSize(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cp.ValidateIdentity(); err != nil {
		return err
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return checkpoint.ErrSizeUnknown
	}
	return checkItemSize(cp.RunID, data)
}
func checkItemSize(id string, payload []byte) error {
	// Attribute names, UTF-8 partition key, up to 19 decimal digits plus
	// numeric overhead, one Boolean byte and the unencoded binary payload.
	const budget = 400*1024 - len("run_idsupersteppayloadpending") - 11 - 1
	if len(payload) > budget-len(id) {
		return checkpoint.ErrTooLarge
	}
	return nil
}
