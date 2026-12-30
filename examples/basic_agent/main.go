// Package main calls an OpenAI model with a local weather tool.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model/openai"
	"github.com/hupe1980/agentmesh/tool"
)

// weatherArgs defines the JSON schema for the weather tool's parameters.
// AgentMesh automatically generates JSON schema from this struct for the LLM.
type weatherArgs struct {
	Location string `json:"location" jsonschema:"description=The city or location to get weather for"`
}

// mockWeatherLookup simulates a weather API call.
// In production, this would query a real weather service.
func mockWeatherLookup(_ context.Context, args weatherArgs) (map[string]any, error) {
	location := strings.TrimSpace(args.Location)
	if location == "" {
		return map[string]any{"error": "missing location"}, nil
	}

	// Return mock weather data
	return map[string]any{
		"location":      location,
		"conditions":    "Partly cloudy",
		"temperature_c": 21.5,
	}, nil
}

func main() {
	// Validate API key is set
	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if apiKey == "" {
		log.Fatalf("OPENAI_API_KEY environment variable is required")
	}

	weatherTool, err := tool.NewFuncTool(
		"get_weather",
		"Lookup the current weather for a given city",
		mockWeatherLookup,
	)
	if err != nil {
		log.Fatalf("failed to create weather tool: %v", err)
	}

	compiled, err := agent.NewReAct(
		openai.NewModel(),
		agent.WithTools(weatherTool),
	)
	if err != nil {
		log.Fatalf("failed to create agent: %v", err)
	}

	// Prepare conversation messages
	system := message.NewSystemMessageFromText(
		"You are a helpful assistant. Call the weather tool when a user asks about weather conditions.",
	)
	human := message.NewHumanMessageFromText("What's the weather like in Berlin right now?")

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fmt.Println("=== Agent Transcript ===")
	fmt.Println()
	i := 0
	for evt, err := range compiled.Run(ctx, []message.Message{system, human}) {
		if err != nil {
			log.Fatal(err)
		}

		if evt == nil {
			continue
		}

		fmt.Printf("[%d] %s\n", i+1, evt.Type())

		switch m := evt.(type) {
		case *message.AIMessage:
			// Display AI's reasoning and responses
			if text := m.String(); text != "" {
				fmt.Printf("    💭 %s\n", text)
			}
			// Show tool calls made by the AI
			if message.HasToolCalls(evt) {
				fmt.Printf("    🔧 Tool calls: %v\n", m.ToolCalls)
			}

		case *message.ToolMessage:
			// Display tool execution results
			fmt.Printf("    ⚙️  Tool result: %s\n", m.String())

		default:
			// Display other message types (system, human)
			if text := evt.String(); text != "" {
				fmt.Printf("    📝 %s\n", text)
			}
		}
		fmt.Println()
		i++
	}
}
