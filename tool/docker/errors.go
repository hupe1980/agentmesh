package docker

import "errors"

var (
	// ErrCommandDenied means no configured command matches the complete argument vector.
	ErrCommandDenied = errors.New("tool/docker: command not allowed")

	// ErrEmptyCommand is returned when a docker command is empty.
	ErrEmptyCommand = errors.New("tool/docker: empty command")
)
