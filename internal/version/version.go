// SPDX-License-Identifier: AGPL-3.0-only

// Package version holds build information set through -ldflags.
package version

import "fmt"

var (
	// Version is the semantic version of the build, "dev" for local builds.
	Version = "dev"
	// Commit is the git commit the binary was built from.
	Commit = "unknown"
	// SourceURL points to the source code of this build, as required by the AGPL.
	SourceURL = "https://github.com/Musiker15/tuplekit"
)

// String returns a one-line description of the build.
func String() string {
	return fmt.Sprintf("tuplekit %s (commit %s)", Version, Commit)
}

// SourceLink returns the link to the exact source of the running build.
func SourceLink() string {
	if Commit == "unknown" || Commit == "" {
		return SourceURL
	}
	return SourceURL + "/tree/" + Commit
}
