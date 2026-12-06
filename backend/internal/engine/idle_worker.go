package engine

import (
	"context"
	"time"
)

type IdleWorker struct {
	stop context.CancelFunc
	done chan struct{}
}

func (q *Queue) StartIdleWorker(tasks ...func(context.Context)) *IdleWorker {
	ctx, cancel := context.WithCancel(context.Background())
	worker := &IdleWorker{stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(worker.done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for next := 0; ; {
			q.RunWhenIdle(ctx, func(idle context.Context) {
				tasks[next](idle)
				next = (next + 1) % len(tasks)
			})
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return worker
}

func (w *IdleWorker) Close() {
	w.stop()
	<-w.done
}
