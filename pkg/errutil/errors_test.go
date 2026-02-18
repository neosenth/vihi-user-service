package errutil

import (
	"context"
	"errors"

	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
)

func TestNewConnectError_NilReturnsNil(t *testing.T) {
	ctx := context.Background()
	err := NewConnectError(ctx, nil)
	assert.NoError(t, err)
}

func TestNewConnectError_MapsSentinelErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		err      error
		wantCode connect.Code
	}{
		{"ErrNotFound", ErrNotFound, connect.CodeNotFound},
		{"ErrAlreadyExists", ErrAlreadyExists, connect.CodeAlreadyExists},
		{"ErrInvalidArgument", ErrInvalidArgument, connect.CodeInvalidArgument},
		{"ErrUnauthenticated", ErrUnauthenticated, connect.CodeUnauthenticated},
		{"ErrPermissionDenied", ErrPermissionDenied, connect.CodePermissionDenied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NewConnectError(ctx, tt.err)
			require.Error(t, got)
			var connectErr *connect.Error
			require.True(t, errors.As(got, &connectErr))
			assert.Equal(t, tt.wantCode, connectErr.Code())
			assert.Len(t, connectErr.Details(), 1)
			detail := connectErr.Details()[0]
			proto, err := detail.Value()
			require.NoError(t, err)
			commonErr, ok := proto.(*commonv1.Error)
			require.True(t, ok)
			assert.NotEmpty(t, commonErr.Code)
			assert.NotEmpty(t, commonErr.Message)
		})
	}
}

func TestNewConnectError_UnknownErrorMapsToInternal(t *testing.T) {
	ctx := context.Background()
	err := NewConnectError(ctx, errors.New("some unknown error"))
	require.Error(t, err)
	var connectErr *connect.Error
	require.True(t, errors.As(err, &connectErr))
	assert.Equal(t, connect.CodeInternal, connectErr.Code())
}

func TestNewConnectError_ConnectErrorPassedThrough(t *testing.T) {
	ctx := context.Background()
	original := connect.NewError(connect.CodeNotFound, errors.New("not found"))
	got := NewConnectError(ctx, original)
	require.Error(t, got)
	assert.Same(t, original, got)
}

func TestNewInvalidArgumentError(t *testing.T) {
	ctx := context.Background()
	msg := "invalid id format"
	fieldDetails := map[string]string{"id": "must be UUID"}
	err := NewInvalidArgumentError(ctx, msg, fieldDetails)
	require.Error(t, err)
	var connectErr *connect.Error
	require.True(t, errors.As(err, &connectErr))
	assert.Equal(t, connect.CodeInvalidArgument, connectErr.Code())
	assert.Equal(t, msg, connectErr.Message())
	assert.Len(t, connectErr.Details(), 1)
	detail := connectErr.Details()[0]
	proto, errDetail := detail.Value()
	require.NoError(t, errDetail)
	commonErr := proto.(*commonv1.Error)
	assert.Equal(t, commonv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT.String(), commonErr.Code)
	assert.Equal(t, msg, commonErr.Message)
	assert.Equal(t, fieldDetails, commonErr.Details)
}

func TestNewInvalidArgumentError_NilDetails(t *testing.T) {
	ctx := context.Background()
	err := NewInvalidArgumentError(ctx, "required", nil)
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestNewRateLimitError(t *testing.T) {
	ctx := context.Background()
	msg := "too many requests"
	retryAfter := int64(600)
	err := NewRateLimitError(ctx, msg, retryAfter)
	require.Error(t, err)
	assert.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	proto, _ := err.(*connect.Error).Details()[0].Value()
	commonErr := proto.(*commonv1.Error)
	assert.Equal(t, "600", commonErr.Details["retry_after_seconds"])
}

func TestNewPermissionDeniedError(t *testing.T) {
	ctx := context.Background()
	msg := "cannot delete this user"
	details := map[string]string{"action": "delete"}
	err := NewPermissionDeniedError(ctx, msg, details)
	require.Error(t, err)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	proto, _ := err.(*connect.Error).Details()[0].Value()
	commonErr := proto.(*commonv1.Error)
	assert.Equal(t, commonv1.ErrorCode_ERROR_CODE_FORBIDDEN.String(), commonErr.Code)
	assert.Equal(t, details, commonErr.Details)
}

func TestNewInternalError(t *testing.T) {
	ctx := context.Background()
	msg := "database connection failed"
	err := NewInternalError(ctx, msg)
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.Contains(t, err.Error(), msg)
}

func TestNewAccountSuspendedError(t *testing.T) {
	ctx := context.Background()
	reason := "violation"
	bannedUntil := "2025-12-31T23:59:59Z"
	err := NewAccountSuspendedError(ctx, reason, bannedUntil)
	require.Error(t, err)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	proto, _ := err.(*connect.Error).Details()[0].Value()
	commonErr := proto.(*commonv1.Error)
	assert.Equal(t, "Your account has been suspended.", commonErr.Message)
	assert.Equal(t, reason, commonErr.Details["reason"])
	assert.Equal(t, bannedUntil, commonErr.Details["banned_until"])
}

func TestNewAccountSuspendedError_EmptyDetails(t *testing.T) {
	ctx := context.Background()
	err := NewAccountSuspendedError(ctx, "", "")
	require.Error(t, err)
	proto, _ := err.(*connect.Error).Details()[0].Value()
	commonErr := proto.(*commonv1.Error)
	assert.Empty(t, commonErr.Details)
}
