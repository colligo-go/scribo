package writer

import (
	"context"
	"time"
)

const endRunTimeout = 5 * time.Second

func endContext(ctx context.Context) (context.Context, context.CancelFunc) {
	endCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(endRunTimeout, cancel) })
	return endCtx, func() {
		stop()
		cancel()
	}
}
