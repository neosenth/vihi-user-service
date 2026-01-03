package middleware

import (
	"context"
	"log"
	"runtime/debug"

	"vihi-user-service/pkg/contextutil"
	"vihi-user-service/pkg/errutil"

	"connectrpc.com/connect"
)

// NewErrorInterceptor creates a Connect interceptor for standardized error handling
func NewErrorInterceptor() connect.UnaryInterceptorFunc {
	interceptor := func(next connect.UnaryFunc) connect.UnaryFunc {
		return connect.UnaryFunc(func(ctx context.Context, req connect.AnyRequest) (res connect.AnyResponse, err error) {
			traceID := contextutil.GetTraceID(ctx)

			// Panic recovery
			defer func() {
				if r := recover(); r != nil {
					stack := debug.Stack()
					log.Printf("[TraceID: %s] PANIC RECOVERED: %v\nStack Trace:\n%s", traceID, r, string(stack))

					// Return a standardized internal error to the client
					err = errutil.NewConnectError(ctx, errutil.ErrInternal)
				}
			}()

			res, err = next(ctx, req)
			if err != nil {
				// Log the error with procedure and trace context
				log.Printf("[TraceID: %s] RPC Error: %v [Procedure: %s]", traceID, err, req.Spec().Procedure)

				// Ensure it's a connect error with our standardized format
				err = errutil.NewConnectError(ctx, err)
				return nil, err
			}

			return res, nil
		})
	}
	return connect.UnaryInterceptorFunc(interceptor)
}
