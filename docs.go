// Package vhworkbench holds the documentation that ships inside the vhwb
// binary. The files are embedded as they are in the repository; nothing is
// copied or re-registered, so the installed binary serves the same text a
// reader of the repository sees. (go:embed cannot reach parent directories,
// which is why this lives at the module root.)
package vhworkbench

import "embed"

// Docs: the README, docs/*.md and the worked example's replay script.
//
//go:embed README.md docs/*.md examples/reader/demo.sh
var Docs embed.FS
