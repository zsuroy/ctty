//go:build !unix && !windows

package ui

import "os"

func enableProbeOutputVT(*os.File) func() { return func() {} }

func flushProbeInput(*os.File) {}
