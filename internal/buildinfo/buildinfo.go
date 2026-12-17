// Package buildinfo carries version metadata injected at link time.
package buildinfo

// Set with -ldflags "-X github.com/vhqtvn/vh-workbench/internal/buildinfo.Version=..." (var, not const).
var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

func String() string { return Version + " (" + Commit + ", " + Date + ")" }
