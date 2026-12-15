package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestShutdownSharesDeadlineAndReportsBothFailures(t *testing.T) {
	stopErr := errors.New("stop failed")
	var appCtx context.Context
	stopApp := func(ctx context.Context) error {
		appCtx = ctx
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > shutdownTimeout || ctx.Err() != nil {
			t.Fatal("expected an active shutdown deadline")
		}
		return stopErr
	}
	disconnect := func(ctx context.Context) error {
		if ctx != appCtx || ctx.Err() != nil {
			t.Fatal("disconnect must use the same active context after stopping the app")
		}
		return errors.New("disconnect failed: mongodb://private")
	}

	err := shutdown(stopApp, disconnect)
	if !errors.Is(err, stopErr) || !strings.Contains(err.Error(), "disconnect from mongodb") {
		t.Fatalf("missing shutdown failure: %v", err)
	}
	if strings.Contains(err.Error(), "mongodb://") {
		t.Error("shutdown error includes the MongoDB URI")
	}
}

func TestShutdownDisconnectsBeforeAppStartup(t *testing.T) {
	err := shutdown(nil, func(context.Context) error { return errors.New("disconnect failed") })
	if err == nil {
		t.Fatal("disconnect failure was ignored")
	}
}
