// Package main runs a single approved argument vector in a local image.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/tool/docker"
)

func main() {
	echo, err := docker.NewTool("status", "alpine:3.24",
		docker.WithAllowedCommands([]string{"echo", "order ready"}))
	if err != nil {
		log.Fatal(err)
	}
	defer echo.Close()
	result, err := echo.Call(context.Background(), `{"command":["echo","order ready"]}`)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(result)
}
