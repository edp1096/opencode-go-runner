package progress

import (
	"context"
	"encoding/json"
	"io"
	"sync"
)

type Run struct {
	mu       sync.Mutex
	enc      *json.Encoder
	err      error
	cancel   context.CancelFunc
	ctx      context.Context
	contexts map[string]context.Context
	stops    map[string]context.CancelFunc
	wg       sync.WaitGroup
	file     string
}

func New(ctx context.Context, w io.Writer, ids []string, cancelFile string) (*Run, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	root, cancel := context.WithCancel(ctx)
	r := &Run{
		ctx:      root,
		cancel:   cancel,
		contexts: make(map[string]context.Context, len(ids)),
		stops:    make(map[string]context.CancelFunc, len(ids)),
		file:     cancelFile,
	}
	if w != nil {
		r.enc = json.NewEncoder(w)
	}
	for _, id := range ids {
		if _, ok := r.contexts[id]; ok {
			continue
		}
		child, stop := context.WithCancel(root)
		r.contexts[id] = child
		r.stops[id] = stop
	}
	if cancelFile != "" {
		if err := r.poll(); err != nil {
			cancel()
			return nil, err
		}
		r.wg.Go(r.watch)
	}
	return r, nil
}

func (r *Run) Context(id string) context.Context {
	if r == nil {
		return context.Background()
	}
	if ctx, ok := r.contexts[id]; ok {
		return ctx
	}
	return r.ctx
}

func (r *Run) Close() {
	if r == nil {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
}
