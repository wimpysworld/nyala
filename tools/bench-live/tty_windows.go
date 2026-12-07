//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"time"
)

func openAndProbeTTY(bool, resolution) (*os.File, terminalInfo, error) {
	return nil, terminalInfo{}, errors.New("bench-live requires a Unix host terminal (Linux or macOS)")
}

func runNyalaTimed(context.Context, *os.File, string, []string, string, time.Duration, time.Duration) error {
	return errors.New("bench-live requires a Unix host terminal (Linux or macOS)")
}

func hostCPUModel(context.Context) string {
	return "unknown"
}
