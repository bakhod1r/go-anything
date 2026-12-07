package process

import (
	"context"
	"errors"
	"sync"
)

// ErrOutputLimit reports a command whose output passed Spec.MaxOutput.
var ErrOutputLimit = errors.New("output limit exceeded")

// Wrapper rewrites a Spec before it starts, for example to run it under a
// sandbox. It is carried by the context, see WithWrapper.
type Wrapper func(Spec) (Spec, error)

type wrapperKey struct{}

// WithWrapper returns a context whose Start calls, and whose Run calls with
// Spec.Original set, pass through w. Without it nothing changes.
func WithWrapper(ctx context.Context, w Wrapper) context.Context {
	return context.WithValue(ctx, wrapperKey{}, w)
}

func wrapSpec(ctx context.Context, spec Spec, always bool) (Spec, error) {
	w, _ := ctx.Value(wrapperKey{}).(Wrapper)
	if w == nil || (!always && !spec.Original) {
		return spec, nil
	}
	return w(spec)
}

// capWriter keeps at most limit bytes and then fails every write.
type capWriter struct {
	mu    sync.Mutex
	buf   []byte
	limit int64
	hit   bool
}

func (c *capWriter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.limit - int64(len(c.buf))
	if int64(len(p)) > room {
		c.buf = append(c.buf, p[:room]...)
		c.hit = true
		return int(room), ErrOutputLimit
	}
	c.buf = append(c.buf, p...)
	return len(p), nil
}
