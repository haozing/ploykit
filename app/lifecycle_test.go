package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type fakeCloser struct{ closed int }

func (f *fakeCloser) Close() error {
	f.closed++
	return nil
}

func TestAppCloseClosesRateLimitClient(t *testing.T) {
	c := &fakeCloser{}
	a := &App{rateLimitClose: c}
	a.Close()
	assert.Equal(t, 1, c.closed)
	a.Close()
	assert.Equal(t, 1, c.closed, "Close is idempotent")
}

func TestAppWaitBackground(t *testing.T) {
	a := &App{}
	done := make(chan struct{})
	a.goBackground(func() { close(done) })
	a.waitBackground(time.Second)
	select {
	case <-done:
	default:
		t.Fatal("waitBackground returned before tracked work completed")
	}
}
