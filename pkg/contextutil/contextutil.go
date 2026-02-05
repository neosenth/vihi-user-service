package contextutil

import "context"

type contextKey string

const (
	TraceIDKey      contextKey = "trace_id"
	UserIDKey       contextKey = "user_id"
	UserUsernameKey contextKey = "user_username"
	ClientIPKey     contextKey = "client_ip"
)

// GetTraceID retrieves the trace ID from context
func GetTraceID(ctx context.Context) string {
	if traceID, ok := ctx.Value(TraceIDKey).(string); ok {
		return traceID
	}
	return "unknown"
}

// WithUserID adds user ID to context
func WithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, UserIDKey, userID)
}

// GetUserID retrieves the user ID from context
func GetUserID(ctx context.Context) string {
	if userID, ok := ctx.Value(UserIDKey).(string); ok {
		return userID
	}
	return ""
}

// WithUserUsername adds username to context
func WithUserUsername(ctx context.Context, username string) context.Context {
	return context.WithValue(ctx, UserUsernameKey, username)
}

// GetUserUsername retrieves the username from context
func GetUserUsername(ctx context.Context) string {
	if username, ok := ctx.Value(UserUsernameKey).(string); ok {
		return username
	}
	return ""
}

// MustGetUserID retrieves the user ID from context, panics if not found
// Use this only when you're certain the auth interceptor has run
func MustGetUserID(ctx context.Context) string {
	userID := GetUserID(ctx)
	if userID == "" {
		panic("user ID not found in context - auth interceptor may not have run")
	}
	return userID
}

// WithClientIP adds client IP to context
func WithClientIP(ctx context.Context, clientIP string) context.Context {
	return context.WithValue(ctx, ClientIPKey, clientIP)
}

// GetClientIP retrieves the client IP from context
func GetClientIP(ctx context.Context) string {
	if clientIP, ok := ctx.Value(ClientIPKey).(string); ok {
		return clientIP
	}
	return ""
}
