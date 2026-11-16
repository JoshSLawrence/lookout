// Package version reports the version of this Lookout build.
package version

// Version is set at build time with
// -ldflags "-X github.com/JoshSLawrence/lookout-v3/server/internal/version.Version=<v>".
// Local builds report "dev".
var Version = "dev"
