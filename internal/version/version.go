// Package version carries build information injected at link time.
package version

// Build-time values, overridden via -ldflags -X.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// Full returns the display version string.
func Full() string {
	if Version == "dev" {
		return "dev"
	}
	return Version
}
