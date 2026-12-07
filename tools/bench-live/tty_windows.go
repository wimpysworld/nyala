//go:build windows

package main

import (
	"context"
	"errors"
	"time"
)

func openAndProbeTTY(bool, resolution) (ttyPair, terminalInfo, error) {
	return ttyPair{}, terminalInfo{}, errors.New("bench-live requires a Unix host terminal (Linux or macOS)")
}

func runNyalaTimed(context.Context, ttyPair, string, []string, string, time.Duration, time.Duration) error {
	return errors.New("bench-live requires a Unix host terminal (Linux or macOS)")
}

func hostCPUModel(context.Context) string {
	return "unknown"
}
