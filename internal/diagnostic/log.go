package diagnostic

import (
	"context"
	"log/slog"
	"reflect"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
)

func Log(ctx context.Context, op, phase string, err error) {
	if err == nil {
		return
	}
	if r, _ := ctx.Value(idKey{}).(*request); r != nil && !r.logged.CompareAndSwap(false, true) {
		return
	}
	d := Inspect(err)
	if len(d.Frames) == 0 {
		d.Frames = capture(3)
	}
	attrs := []any{"operation", label(op), "phase", label(phase), "kind", d.Kind, "cause_type", d.Type, "driver", d.Driver, "driver_code", d.Code, "request_id", RequestID(ctx), "diagnostic_id", uuid.NewString(), "source", d.Source, "frames", d.Frames, "secondary_type", d.SecondaryType, "committed", d.Committed, "transient", d.Transient, "outcome_unknown", d.Kind == "outcome_unknown"}
	if d.Operation != "" {
		attrs = append(attrs, "first_operation", d.Operation, "first_phase", d.Phase)
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		attrs = append(attrs, "trace_id", sc.TraceID().String())
	}
	if e, ok := err.(*Secondary); ok && e.Cleanup != nil {
		c := Inspect(e.Cleanup)
		attrs = append(attrs, "secondary_kind", c.Kind, "secondary_driver", c.Driver, "secondary_code", c.Code, "secondary_source", c.Source, "secondary_frames", c.Frames)
	}
	if v, ok := ctx.Value(deliveryKey{}).(deliveryFact); ok {
		attrs = append(attrs, "delivery_state", v.state, "ack_unknown", v.ackUnknown, "delivery_code", v.code)
	}
	if attempt, ok := ctx.Value(attemptKey{}).(int); ok {
		attrs = append(attrs, "attempt", attempt)
	}
	if count, ok := ctx.Value(aggregateKey{}).(uint64); ok {
		attrs = append(attrs, "failures_since_log", count)
	}
	if id, _ := ctx.Value(upstreamKey{}).(string); id != "" {
		attrs = append(attrs, "upstream_request_id", id)
	}
	slog.ErrorContext(ctx, "operation failed", attrs...)
}

// Panic never formats the panic value. Its stack is captured while unwinding.
func Panic(ctx context.Context, op string, value any) {
	if r, _ := ctx.Value(idKey{}).(*request); r != nil {
		r.logged.Store(true)
	}
	typ := "nil"
	if value != nil {
		typ = safeType(reflect.TypeOf(value))
	}
	slog.ErrorContext(ctx, "panic recovered", "operation", label(op), "phase", "panic", "kind", "internal", "panic_type", typ, "request_id", RequestID(ctx), "diagnostic_id", uuid.NewString(), "source", "panic_unwind", "frames", capture(3))
}
