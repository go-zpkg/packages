// Package builder carries the files of this directory that Go programs read.
//
// inputcheck judges a dispatch from its inputs alone and runs from any working
// directory, so the toolchain list is embedded rather than opened by path.
package builder

import _ "embed"

// ToolchainPath is where Toolchain lives in the repository, for messages.
const ToolchainPath = "builder/toolchain.txt"

// Toolchain is builder/toolchain.txt, the packages of the sovereign rootfs.
//
//go:embed toolchain.txt
var Toolchain string
