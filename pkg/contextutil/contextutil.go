package contextutil

import "context"

type contextKey string

const TraceIDKey contextKey = "trace_id"

// GetTraceID retrieves the trace ID from context
func GetTraceID(ctx context.Context) string {
	if traceID, ok := ctx.Value(TraceIDKey).(string); ok {
		return traceID
	}
	return "unknown"
}
