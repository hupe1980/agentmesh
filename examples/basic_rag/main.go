// Package main demonstrates Retrieval-Augmented Generation (RAG) using AgentMesh.
// This example shows:
//   - Setting up an in-memory vector store with OpenAI embeddings
//   - Creating a RAG agent that retrieves relevant context before generating
//   - Streaming responses for real-time output
//   - Using the agent.NewRAG builder for clean configuration
//
// Set OPENAI_API_KEY and run go run ./examples/basic_rag from the repository root.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/hupe1980/agentmesh/agent"
	embeddingOpenAI "github.com/hupe1980/agentmesh/embedding/openai"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model/openai"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/vectorstore"
	vsmemory "github.com/hupe1980/agentmesh/vectorstore/memory"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func run() error {
	// Validate API key is set
	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if apiKey == "" {
		return fmt.Errorf("OPENAI_API_KEY environment variable is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	fmt.Println("=== AgentMesh Basic RAG Example ===")
	fmt.Println()

	// Step 1: Create embedder and vector store
	fmt.Println("Setting up vector store with OpenAI embeddings...")

	embedder := embeddingOpenAI.NewEmbedder()
	store := vsmemory.New()
	embeddingStore := vectorstore.NewEmbeddingStore(store, embedder)

	// Step 2: Add knowledge documents
	documents := []string{
		"AgentMesh is a Go framework for building AI agents using a graph-based execution model.",
		"The framework uses bulk synchronous parallel (BSP) rounds.",
		"Siblings can finish in any order. The graph merges their writes by node name at the end of each round.",
		"Checkpointing in AgentMesh enables time-travel debugging and state persistence.",
		"Tools in AgentMesh allow agents to interact with external systems like APIs and databases.",
		"The message system supports multi-modal content including text, images, and tool calls.",
		"Middleware provides cross-cutting concerns like logging, retries, and rate limiting.",
		"RAG (Retrieval-Augmented Generation) combines retrieval with LLM generation for grounded answers.",
		"AgentMesh supports streaming responses for real-time output of partial results.",
	}

	metadata := []vectorstore.Metadata{
		{"topic": "overview"},
		{"topic": "execution"},
		{"topic": "execution-rationale"},
		{"topic": "debugging"},
		{"topic": "tools"},
		{"topic": "messages"},
		{"topic": "middleware"},
		{"topic": "rag"},
		{"topic": "streaming"},
	}

	if err := embeddingStore.AddTexts(ctx, documents, metadata); err != nil {
		return fmt.Errorf("failed to add documents: %w", err)
	}

	fmt.Printf("Added %d documents to knowledge base\n\n", len(documents))

	// Step 3: Create retriever
	retriever := retrieval.NewVectorStoreRetriever(store, embedder,
		retrieval.WithK(5),
	)

	// Step 4: Create RAG agent with streaming enabled
	ragAgent, err := agent.NewRAG(
		openai.NewModel(),
		retriever,
		agent.WithInstructions("Answer questions about AgentMesh concisely."),
		agent.WithEvidenceLimits(4, 8<<10),
		agent.WithStreaming(true),
	)
	if err != nil {
		return fmt.Errorf("failed to create RAG agent: %w", err)
	}

	// Step 5: Ask a question
	question := "What execution model does AgentMesh use and why?"
	fmt.Printf("Question: %s\n\n", question)
	fmt.Print("Answer: ")

	input := []message.Message{message.NewHumanMessageFromText(question)}
	previewed := false
	for msg, err := range ragAgent.Run(ctx, input) {
		if errors.Is(err, agent.ErrNoEvidence) {
			fmt.Println("No eligible sources.")
			return nil
		}
		if err != nil {
			return fmt.Errorf("answer incomplete: %w", err)
		}
		switch m := msg.(type) {
		case *message.AIMessageChunk:
			if text := m.String(); text != "" {
				fmt.Print(text)
				previewed = true
			}
		case *message.AIMessage:
			// A buffered provider can return the complete answer directly.
			if !previewed {
				fmt.Print(m.String())
			}
		}
	}
	fmt.Println()
	return nil
}
