//go:build storage

package integration_test

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	_ "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/checkpoint"
	ddb "github.com/hupe1980/agentmesh/checkpoint/dynamodb"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestStorageServers(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		password := uuid.NewString()
		testSQLServer(t, "postgres:17-alpine", "5432/tcp", "pgx", map[string]string{"POSTGRES_PASSWORD": password}, func(addr string) string {
			return fmt.Sprintf("postgres://postgres:%s@%s/postgres?sslmode=disable", password, addr)
		})
	})
	t.Run("mysql", func(t *testing.T) {
		password := uuid.NewString()
		testSQLServer(t, "mysql:8.4", "3306/tcp", "mysql", map[string]string{"MYSQL_DATABASE": "work", "MYSQL_USER": "worker", "MYSQL_PASSWORD": password, "MYSQL_RANDOM_ROOT_PASSWORD": "yes"}, func(addr string) string {
			return fmt.Sprintf("worker:%s@tcp(%s)/work", password, addr)
		})
	})
	t.Run("dynamodb", testDynamoDBLocal)
}

func testSQLServer(t *testing.T, image string, port string, driver string, env map[string]string, dsn func(string) string) {
	ctx := t.Context()
	url := func(host string, p network.Port) string { return dsn(net.JoinHostPort(host, p.Port())) }
	c, err := testcontainers.Run(ctx, image, testcontainers.WithExposedPorts(port), loopbackPort(port), testcontainers.WithEnv(env), testcontainers.WithWaitStrategy(wait.ForSQL(port, driver, url)))
	testcontainers.CleanupContainer(t, c)
	require.NoError(t, err)
	addr, err := c.PortEndpoint(ctx, port, "")
	require.NoError(t, err)
	storageContract(t, sqlStore(t, driver, dsn(addr)))
}

func testDynamoDBLocal(t *testing.T) {
	ctx := t.Context()
	c, err := testcontainers.Run(ctx, "amazon/dynamodb-local@sha256:6ada631ec7aa5fc83446855eb17233e3dad184fec47477e8140c6c569cfe0c86", testcontainers.WithExposedPorts("8000/tcp"), loopbackPort("8000/tcp"), testcontainers.WithWaitStrategy(wait.ForListeningPort("8000/tcp").SkipInternalCheck()))
	testcontainers.CleanupContainer(t, c)
	require.NoError(t, err)
	endpoint, err := c.PortEndpoint(ctx, "8000/tcp", "http")
	require.NoError(t, err)
	client := func() *dynamodb.Client {
		return dynamodb.New(dynamodb.Options{
			Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("local", "local", ""), BaseEndpoint: aws.String(endpoint),
		})
	}
	// Docker can accept TCP connections before the local service can handle requests.
	probe := client()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		ready, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, err := probe.ListTables(ready, &dynamodb.ListTablesInput{}, func(o *dynamodb.Options) { o.RetryMaxAttempts = 1 })
		assert.NoError(c, err)
	}, time.Minute, 250*time.Millisecond)
	require.NoError(t, ddb.NewCheckpointer(client()).CreateTable(ctx))
	require.NoError(t, dynamodb.NewTableExistsWaiter(client()).Wait(ctx, &dynamodb.DescribeTableInput{TableName: aws.String("agentmesh-checkpoints")}, time.Minute))
	open := func() checkpoint.Checkpointer { return ddb.NewCheckpointer(client()) }
	storageContract(t, open)
	// Force a Query and Scan to cross DynamoDB's 1 MiB page boundary.
	s := open()
	for i := int64(1); i <= 6; i++ {
		cp := &checkpoint.Checkpoint{RunID: "large", Superstep: i, State: map[string]any{"payload": strings.Repeat("x", 200000)}}
		if i == 1 || i == 6 {
			cp.PausedNodes = []string{"review"}
		}
		require.NoError(t, s.Save(ctx, cp))
	}
	history, err := s.List(ctx, "large")
	require.NoError(t, err)
	require.Len(t, history, 6)
	queue, err := s.ListPendingApprovals(ctx)
	require.NoError(t, err)
	require.Len(t, queue, 1)
	require.Equal(t, int64(6), queue[0].Superstep)
	require.NoError(t, s.Delete(ctx, "large"))
	history, err = s.List(ctx, "large")
	require.NoError(t, err)
	require.Empty(t, history)
}

func loopbackPort(port string) testcontainers.CustomizeRequestOption {
	return testcontainers.WithHostConfigModifier(func(cfg *container.HostConfig) {
		cfg.PortBindings = network.PortMap{network.MustParsePort(port): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
	})
}
