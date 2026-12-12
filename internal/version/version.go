// Package version holds build information set through -ldflags.
package version

// Version is the application version, e.g. "v1.2.0". Set at build time with
// -ldflags "-X github.com/amqq/SSHCab/internal/version.Version=v1.2.0".
var Version = "dev"

// Commit is the git commit the binary was built from.
var Commit = "none"
