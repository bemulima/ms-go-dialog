package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestOwnerExitCodeRetainsFailureMeaning(t *testing.T) {
	ctx := context.Background()
	conflict := fmt.Errorf("owner: %w", &HTTPError{Status: http.StatusConflict})
	if ownerExitCode(ctx, conflict) != 4 {
		t.Error("typed conflict lost")
	}
	if ownerExitCode(ctx, &HTTPError{Status: http.StatusUnauthorized}) != 1 {
		t.Error("auth failure is not a conflict")
	}
	if ownerExitCode(ctx, context.DeadlineExceeded) != 1 {
		t.Error("timeout treated as user cancellation")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if ownerExitCode(cancelled, errors.New("interrupted transport")) != 130 {
		t.Error("caller cancellation lost")
	}
}
