// Package version reports which source revision this binary was built from.
//
// `go build` inside a git checkout stamps the commit automatically
// (runtime/debug.BuildInfo, -buildvcs=auto). Builds outside git can set it
// explicitly:
//
//	go build -ldflags "-X webterm/internal/version.Commit=<sha> -X webterm/internal/version.BuildTime=<RFC3339>"
package version

import (
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// Set by -ldflags (optional; overrides the VCS stamp).
var (
	Commit    = ""
	BuildTime = ""
)

type Info struct {
	Commit     string     `json:"commit"`      // full sha, "" when unknown
	Short      string     `json:"short"`       // first 7 chars
	CommitTime *time.Time `json:"commit_time"` // time of that commit
	Modified   bool       `json:"modified"`    // built with uncommitted local changes
	BuildTime  string     `json:"build_time"`  // from ldflags when given
	GoVersion  string     `json:"go_version"`
}

var (
	once sync.Once
	info Info
)

func Get() Info {
	once.Do(func() {
		info.GoVersion = runtime.Version()
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					info.Commit = s.Value
				case "vcs.time":
					if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
						info.CommitTime = &t
					}
				case "vcs.modified":
					info.Modified = s.Value == "true"
				}
			}
		}
	})
	out := info
	if Commit != "" {
		out.Commit = Commit
	}
	out.BuildTime = BuildTime
	if len(out.Commit) >= 7 {
		out.Short = out.Commit[:7]
	}
	return out
}
