// Package docker runs tool commands in containers.
//
// The host selects the Docker daemon, image and execution options. Scope
// privileges, mounts and network access to the intended command. Keep daemon
// credentials and host secrets out of model arguments. Review commands before
// enabling side effects.
package docker
