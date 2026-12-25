package renderx

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// The renderx prelude routes emitted directives into globalThis.__ploykit_directives__
// (fixtures read them there). The real runtime keeps its own per-render array and
// only forwards to the previous host, so without a per-render reset that global
// array retains every render's head payload for the life of the pooled QuickJS
// runtime — measured on zhanoo.com 2026-12-25: ~22k renders accumulated to the
// wasm module's 128MB linear-memory cap and every render then failed with
// "out of memory" until the pool was restarted.
func TestRenderResetsDirectiveGlobal(t *testing.T) {
	bundle := []byte(`
globalThis.__ploykit_render__ = function(pageId, location, propsJson){
  globalThis.__ploykit_host__.directive('head', '[]');
  return JSON.stringify({html: 'dirs:' + globalThis.__ploykit_directives__.length, directives: []});
};`)
	p, err := NewEnginePool(bundle, PoolOptions{Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i := 0; i < 3; i++ {
		res, err := p.Render(context.Background(), "x", "/x", json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("render %d: %v", i, err)
		}
		if res.HTML != "dirs:1" {
			t.Fatalf("render %d: html = %q, want dirs:1 (directive global must reset per render)", i, res.HTML)
		}
	}
}

// An OOM leaves the QuickJS runtime's malloc state pinned at the cap, so every
// later render on that instance also fails with "out of memory". The pool must
// retire it and replace it with a fresh instance.
func TestRenderRetiresInstanceOnOOM(t *testing.T) {
	bundle := []byte(`
globalThis.__ploykit_render__ = function(pageId, location, propsJson){
  if (location === '/boom') {
    var arr = [];
    for (var i = 0; i < 30000; i++) arr.push('x'.repeat(8192));
  }
  return JSON.stringify({html: 'ok', directives: []});
};`)
	p, err := NewEnginePool(bundle, PoolOptions{Size: 1, RenderTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.Render(context.Background(), "x", "/boom", json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected OOM error")
	}
	res, err := p.Render(context.Background(), "x", "/ok", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("pool did not recover after OOM: %v", err)
	}
	if res.HTML != "ok" {
		t.Fatalf("html = %q, want ok", res.HTML)
	}
}
