package writer

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestEndContextIsLimitedOnlyByASignal(t *testing.T) {
	tests := []struct {
		name          string
		signalledWhen string
	}{
		{"signal while the run is being closed", "during"},
		{"signal before the run is closed", "before"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, signal := context.WithCancel(context.Background())
				defer signal()
				if tt.signalledWhen == "before" {
					signal()
				}
				endCtx, release := endContext(ctx)
				defer release()

				if tt.signalledWhen == "during" {
					time.Sleep(time.Hour)
					if err := endCtx.Err(); err != nil {
						t.Fatalf("an hour without a signal: %v, want no limit", err)
					}
					signal()
				}
				time.Sleep(endRunTimeout - time.Millisecond)
				if err := endCtx.Err(); err != nil {
					t.Errorf("%v after the signal: %v, want time left", endRunTimeout-time.Millisecond, err)
				}
				time.Sleep(2 * time.Millisecond)
				if endCtx.Err() == nil {
					t.Errorf("still open %v after the signal", endRunTimeout+time.Millisecond)
				}
			})
		})
	}
}

func TestReleasingAnEndContextEndsIt(t *testing.T) {
	endCtx, release := endContext(context.Background())
	release()
	if endCtx.Err() == nil {
		t.Error("still open after it was released")
	}
}
