// Package version holds the build version shared by the CLI, MCP shim and daemon.
package version

import (
	"fmt"
	"os"
	"sync"

	"ucu/internal/fileutil"
)

// Version is the release version. make VERSION=x.y.z builds another, for trying updates.
var Version = "0.2.0"

// Build is set at link time (make build) to the commit and build time.
var Build string

var identity = sync.OnceValue(func() string {
	if Build != "" {
		return Version + " " + Build
	}
	exe, err := fileutil.Executable()
	if err != nil {
		return Version
	}
	info, err := os.Stat(exe)
	if err != nil {
		return Version
	}
	return fmt.Sprintf("%s %s %d", Version, exe, info.ModTime().UnixNano())
})

// Identity names this exact binary. A client that finds a daemon with another
// identity (an upgrade or a rebuild) replaces it.
func Identity() string { return identity() }
