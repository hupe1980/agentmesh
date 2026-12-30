//go:build !darwin && !linux

package main

import "os"

func peakBytes(*os.ProcessState) int64 { return 0 }
