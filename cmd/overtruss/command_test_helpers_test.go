package main

import (
	"context"
	"io"
	"os"

	"github.com/jrepp/overtruss/internal/engine"
)

func testProcessConfig() processConfig {
	return processConfig{base: os.Getenv(baseEnv), point: os.Getenv(pointEnv), environ: os.Environ()}
}

func checkCmd(ctx context.Context, args []string) int {
	return checkCmdWithConfig(ctx, args, testProcessConfig())
}

func auditCmd(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	return auditCmdWithConfig(ctx, stdout, stderr, args, testProcessConfig())
}

func findingsCmd(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	return findingsCmdWithConfig(ctx, stdout, stderr, args, testProcessConfig())
}

func freezeCmd(ctx context.Context, args []string) int {
	return freezeCmdWithConfig(ctx, args, testProcessConfig())
}


func newBindings(root string, reg *engine.Registry) bindings {
	return newBindingsContext(context.Background(), root, reg, os.Environ())
}
