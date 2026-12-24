package quickjs_test

import (
	"errors"
	"strings"
	"testing"

	qjs "github.com/haozing/ploykit/platform/renderx/internal/qjs"
)

// A string with an embedded NUL must survive Context.String -> Value.String
// intact (the old strlen-based path truncated at the NUL).
func TestContextStringPreservesNULBytes(t *testing.T) {
	rt, err := qjs.NewRuntime()
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()
	ctx, err := rt.NewContext()
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	defer ctx.Close()

	in := "ab\x00cd"
	v := ctx.String(in)
	defer v.Free()
	if got := v.String(); got != in {
		t.Fatalf("String roundtrip = %q (len %d), want %q (len %d)", got, len(got), in, len(in))
	}
}

// ToStringFull must surface JS conversion failures as errors and consume the
// pending exception so the reuse-pooled context is not poisoned for the next
// render.
func TestEvalToStringConversionFailureIsErrorAndClearsException(t *testing.T) {
	rt, err := qjs.NewRuntime()
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()
	ctx, err := rt.NewContext()
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	defer ctx.Close()

	if _, err := ctx.EvalToString("Symbol('abc')", "sym.js"); err == nil {
		t.Fatal("EvalToString(Symbol) = nil error, want conversion error")
	}
	if got, err := ctx.EvalToString("1+1", "after.js"); err != nil || got != "2" {
		t.Fatalf("context poisoned after failed conversion: got %q err=%v", got, err)
	}
}

func TestRuntimeAndContextCloseAreIdempotent(t *testing.T) {
	rt, err := qjs.NewRuntime()
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	ctx, err := rt.NewContext()
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	if err := ctx.Close(); err != nil {
		t.Fatalf("first Context.Close: %v", err)
	}
	if err := ctx.Close(); err != nil {
		t.Fatalf("second Context.Close: %v", err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("first Runtime.Close: %v", err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("second Runtime.Close: %v", err)
	}
}

func TestEvalAfterCloseReturnsErrClosed(t *testing.T) {
	rt, err := qjs.NewRuntime()
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	ctx, err := rt.NewContext()
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	defer rt.Close()
	if err := ctx.Close(); err != nil {
		t.Fatalf("Context.Close: %v", err)
	}
	if _, err := ctx.EvalToString("1+1", "closed.js"); !errors.Is(err, qjs.ErrClosed) {
		t.Fatalf("EvalToString after Close = %v, want ErrClosed", err)
	}
}

// A panic inside a Go host callback must not unwind through wazero; it is
// turned into a JS exception and surfaces as a normal eval error.
func TestHostCallbackPanicBecomesJSException(t *testing.T) {
	rt, err := qjs.NewRuntime()
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()
	ctx, err := rt.NewContext()
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	fn := ctx.Function("boom", func(*qjs.Context, qjs.Value, []qjs.Value) qjs.Value {
		panic("host callback exploded")
	})
	defer fn.Free()
	if err := ctx.SetGlobal("boom", fn); err != nil {
		t.Fatalf("SetGlobal: %v", err)
	}
	_, err = ctx.EvalToString("boom()", "panic.js")
	if err == nil {
		t.Fatal("EvalToString(boom()) = nil error, want JS exception")
	}
	if !strings.Contains(err.Error(), "host callback panic") {
		t.Fatalf("panic error = %v, want it to mention host callback panic", err)
	}
	if err := ctx.Close(); err != nil {
		t.Fatalf("Context.Close: %v", err)
	}
}
