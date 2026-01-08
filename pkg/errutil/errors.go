package errutil

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"vihi-user-service/pkg/contextutil"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
)

// Internal errors that can be mapped to public ones
var (
	ErrNotFound         = errors.New("resource not found")
	ErrAlreadyExists    = errors.New("resource already exists")
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrUnauthenticated  = errors.New("unauthenticated")
	ErrPermissionDenied = errors.New("permission denied")
	ErrInternal         = errors.New("internal error")
)

// NewConnectError maps internal errors to Connect errors with standardized details.
// It accepts a context to extract the trace_id.
func NewConnectError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}

	// Check if it's already a connect error
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return connectErr
	}

	code := connect.CodeInternal
	errorCode := commonv1.ErrorCode_ERROR_CODE_INTERNAL
	publicMsg := "An unexpected error occurred. Please try again later."

	// Get trace ID from context
	traceID := contextutil.GetTraceID(ctx)

	// Map internal errors to codes and safer public messages
	switch {
	case errors.Is(err, ErrNotFound):
		code = connect.CodeNotFound
		errorCode = commonv1.ErrorCode_ERROR_CODE_NOT_FOUND
		publicMsg = err.Error()
	case errors.Is(err, ErrAlreadyExists):
		code = connect.CodeAlreadyExists
		errorCode = commonv1.ErrorCode_ERROR_CODE_ALREADY_EXISTS
		publicMsg = err.Error()
	case errors.Is(err, ErrInvalidArgument):
		code = connect.CodeInvalidArgument
		errorCode = commonv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
		publicMsg = err.Error()
	case errors.Is(err, ErrUnauthenticated):
		code = connect.CodeUnauthenticated
		errorCode = commonv1.ErrorCode_ERROR_CODE_UNAUTHORIZED
		publicMsg = "Authentication is required to access this resource."
	case errors.Is(err, ErrPermissionDenied):
		code = connect.CodePermissionDenied
		errorCode = commonv1.ErrorCode_ERROR_CODE_FORBIDDEN
		publicMsg = "You do not have permission to perform this action."
	case connect.CodeOf(err) == connect.CodeResourceExhausted:
		code = connect.CodeResourceExhausted
		errorCode = commonv1.ErrorCode_ERROR_CODE_RATE_LIMIT_EXCEEDED
		publicMsg = "Too many requests. Please slow down."
	}

	// Create standardized error detail
	detail := &commonv1.Error{
		Code:    errorCode.String(),
		Message: publicMsg,
		TraceId: traceID,
	}

	resErr := connect.NewError(code, errors.New(publicMsg))

	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		resErr.AddDetail(d)
	}

	return resErr
}

// NewInvalidArgumentError creates a detailed invalid argument error with field violations
func NewInvalidArgumentError(ctx context.Context, msg string, fieldDetails map[string]string) error {
	traceID := contextutil.GetTraceID(ctx)

	detail := &commonv1.Error{
		Code:    commonv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT.String(),
		Message: msg,
		TraceId: traceID,
		Details: fieldDetails,
	}

	resErr := connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		resErr.AddDetail(d)
	}
	return resErr
}

// NewRateLimitError creates a rate limit error with retry after information
func NewRateLimitError(ctx context.Context, msg string, retryAfterSeconds int64) error {
	traceID := contextutil.GetTraceID(ctx)

	detail := &commonv1.Error{
		Code:    commonv1.ErrorCode_ERROR_CODE_RATE_LIMIT_EXCEEDED.String(),
		Message: msg,
		TraceId: traceID,
		Details: map[string]string{
			"retry_after_seconds": fmt.Sprintf("%d", retryAfterSeconds),
		},
	}

	resErr := connect.NewError(connect.CodeResourceExhausted, errors.New(msg))
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		resErr.AddDetail(d)
	}
	return resErr
}

// NewInternalError creates an internal error
func NewInternalError(ctx context.Context, msg string) error {
	traceID := contextutil.GetTraceID(ctx)

	detail := &commonv1.Error{
		Code:    commonv1.ErrorCode_ERROR_CODE_INTERNAL.String(),
		Message: msg,
		TraceId: traceID,
	}

	resErr := connect.NewError(connect.CodeInternal, errors.New(msg))
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		resErr.AddDetail(d)
	}
	return resErr
}

// NewPermissionDeniedError creates a permission denied error with optional details
func NewPermissionDeniedError(ctx context.Context, msg string, details map[string]string) error {
	traceID := contextutil.GetTraceID(ctx)

	detail := &commonv1.Error{
		Code:    commonv1.ErrorCode_ERROR_CODE_FORBIDDEN.String(),
		Message: msg,
		TraceId: traceID,
		Details: details,
	}

	resErr := connect.NewError(connect.CodePermissionDenied, errors.New(msg))
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		resErr.AddDetail(d)
	}
	return resErr
}

// NewAccountSuspendedError creates an error for banned/suspended accounts
func NewAccountSuspendedError(ctx context.Context, reason string, bannedUntil string) error {
	traceID := contextutil.GetTraceID(ctx)

	details := map[string]string{}
	if reason != "" {
		details["reason"] = reason
	}
	if bannedUntil != "" {
		details["banned_until"] = bannedUntil
	}

	detail := &commonv1.Error{
		Code:    commonv1.ErrorCode_ERROR_CODE_FORBIDDEN.String(),
		Message: "Your account has been suspended.",
		TraceId: traceID,
		Details: details,
	}

	resErr := connect.NewError(connect.CodePermissionDenied, errors.New("account suspended"))
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		resErr.AddDetail(d)
	}
	return resErr
}
