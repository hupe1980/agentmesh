package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hupe1980/agentmesh/internal/jsonschema"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/tool"
)

// Compile-time check to ensure Tool implements tool.Tool interface.
var _ tool.Tool = (*Tool)(nil)

// Args defines the JSON schema for the Docker tool input.
type Args struct {
	Command []string `json:"command" jsonschema:"required,description=Exact allowed Docker command and arguments in order"`
}

// Options configures a Docker tool.
type Options struct {
	// Description explains what the tool does (shown to LLM)
	Description string

	// Timeout for command execution (default: 30s)
	Timeout time.Duration

	// NetworkMode controls network access ("none", "bridge", "host")
	// Default is "none" for maximum isolation.
	NetworkMode string

	// AllowedCommands contains the complete argument vectors permitted for this image.
	AllowedCommands [][]string

	// MemoryLimit in bytes (default: 256MB)
	MemoryLimit int64

	// CPUQuota (100000 = 1 CPU, default: 50000 = 0.5 CPU)
	CPUQuota int64

	// PullImage pulls the image before each run
	PullImage bool

	// User sets the user inside the container (e.g., "1000:1000")
	User string

	// WorkingDir sets the working directory inside the container
	WorkingDir string
}

// Option is a functional option for configuring a Docker tool.
type Option func(*Options)

// WithDescription sets the tool description shown to the LLM.
func WithDescription(description string) Option {
	return func(o *Options) {
		o.Description = description
	}
}

// WithTimeout sets the execution timeout.
func WithTimeout(timeout time.Duration) Option {
	return func(o *Options) {
		o.Timeout = timeout
	}
}

// WithNetworkMode sets the container network mode.
// Valid values: "none" (default), "bridge", "host".
func WithNetworkMode(mode string) Option {
	return func(o *Options) {
		o.NetworkMode = mode
	}
}

// WithAllowedCommands permits exact Docker command vectors. The image
// determines the entrypoint. Review it together with each allowed vector.
func WithAllowedCommands(commands ...[]string) Option {
	return func(o *Options) { o.AllowedCommands = commands }
}

// WithMemoryLimit sets the container memory limit in bytes.
func WithMemoryLimit(limit int64) Option {
	return func(o *Options) {
		o.MemoryLimit = limit
	}
}

// WithCPUQuota sets the CPU quota (100000 = 1 CPU).
func WithCPUQuota(quota int64) Option {
	return func(o *Options) {
		o.CPUQuota = quota
	}
}

// WithPullImage enables pulling the image before running.
func WithPullImage(pull bool) Option {
	return func(o *Options) {
		o.PullImage = pull
	}
}

// WithUser sets the user inside the container (e.g., "1000:1000").
func WithUser(user string) Option {
	return func(o *Options) {
		o.User = user
	}
}

// WithWorkingDir sets the working directory inside the container.
func WithWorkingDir(dir string) Option {
	return func(o *Options) {
		o.WorkingDir = dir
	}
}

// Tool implements tool.Tool for Docker-based command execution.
// It provides sandboxed execution of containerized commands with
// configurable resource limits and network isolation.
type Tool struct {
	name   string
	image  string
	opts   Options
	runner *Runner
	schema map[string]any
}

// NewTool creates a Docker tool. Supply at least one exact command with
// [WithAllowedCommands]. Use [Runner] for application-controlled commands.
func NewTool(name, image string, optFns ...Option) (*Tool, error) {
	if err := validate.All(
		validate.NotEmpty(name, "tool name"),
		validate.NotEmpty(image, "docker image"),
	); err != nil {
		return nil, err
	}

	opts := Options{
		Timeout:     30 * time.Second,
		NetworkMode: "none",            // Isolated by default
		MemoryLimit: 256 * 1024 * 1024, // 256MB
		CPUQuota:    50000,             // 0.5 CPU
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	if len(opts.AllowedCommands) == 0 {
		return nil, ErrCommandDenied
	}
	allowed := make([][]string, len(opts.AllowedCommands))
	for i, command := range opts.AllowedCommands {
		if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
			return nil, ErrEmptyCommand
		}
		allowed[i] = slices.Clone(command)
	}
	opts.AllowedCommands = allowed
	runner, err := NewRunner()
	if err != nil {
		return nil, err
	}

	schema, err := jsonschema.MapFromStruct(Args{})
	if err != nil {
		_ = runner.Close()
		return nil, fmt.Errorf("docker/tool: failed to create schema: %w", err)
	}

	return &Tool{
		name:   name,
		image:  image,
		opts:   opts,
		runner: runner,
		schema: schema,
	}, nil
}

// Name returns the tool name.
func (t *Tool) Name() string { return t.name }

// Description returns the tool description.
func (t *Tool) Description() string { return t.opts.Description }

// Definition returns the tool definition with JSON schema.
func (t *Tool) Definition() *tool.Definition {
	return &tool.Definition{
		Type: "function",
		Function: tool.FunctionDefinition{
			Name:        t.name,
			Description: t.opts.Description,
			Parameters:  t.schema,
		},
	}
}

// Call executes the tool with JSON-serialized arguments.
// The command is parsed from the JSON input and executed in a Docker container.
func (t *Tool) Call(ctx context.Context, argsJSON string) (any, error) {
	var args Args
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("docker/tool: invalid arguments: %w", err)
	}

	if len(args.Command) == 0 {
		return nil, ErrEmptyCommand
	}
	if !slices.ContainsFunc(t.opts.AllowedCommands, func(allowed []string) bool { return slices.Equal(allowed, args.Command) }) {
		return nil, ErrCommandDenied
	}
	result, err := t.runner.Run(ctx, Config{
		Image:       t.image,
		Command:     args.Command,
		Timeout:     t.opts.Timeout,
		NetworkMode: t.opts.NetworkMode,
		MemoryLimit: t.opts.MemoryLimit,
		CPUQuota:    t.opts.CPUQuota,
		PullImage:   t.opts.PullImage,
		User:        t.opts.User,
		WorkingDir:  t.opts.WorkingDir,
	})
	if err != nil {
		return nil, err
	}

	// Format output for LLM
	output := string(result.Stdout)
	if len(result.Stderr) > 0 {
		output += "\n[stderr]: " + string(result.Stderr)
	}

	if result.ExitCode != 0 {
		output += fmt.Sprintf("\n[exit code]: %d", result.ExitCode)
	}

	return output, nil
}

// Close releases resources associated with the tool.
func (t *Tool) Close() error {
	return t.runner.Close()
}
