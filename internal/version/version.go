// Package version exposes build-time version metadata injected via -ldflags.
package version

import "runtime"

var (
	// Version is the release tag (for example v0.1.0) or "dev" for local builds.
	Version = "dev"
	// Commit is the short VCS revision the binary was built from.
	Commit = "unknown"
	// BuildDate is the UTC build timestamp in RFC3339 format.
	BuildDate = "unknown"
)

// Info is the JSON-friendly build information exposed by the API and CLI.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
}

// Current returns the compiled build metadata.
func Current() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
	}
}
