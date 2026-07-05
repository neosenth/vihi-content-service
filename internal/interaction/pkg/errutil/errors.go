package errutil

import (
	"errors"

	"connectrpc.com/connect"
)

// Common error definitions
var (
	// Not found errors
	ErrVideoNotFound    = errors.New("video not found")
	ErrCommentNotFound  = errors.New("comment not found")
	ErrViewNotFound     = errors.New("view session not found")
	ErrBookmarkNotFound = errors.New("bookmark not found")

	// Access errors
	ErrAccessDenied = errors.New("access denied")
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
	ErrNotOwner     = errors.New("not the owner of this resource")

	// Validation errors
	ErrInvalidInput        = errors.New("invalid input")
	ErrInvalidVideoID      = errors.New("invalid video ID")
	ErrInvalidCommentID    = errors.New("invalid comment ID")
	ErrInvalidUserID       = errors.New("invalid user ID")
	ErrInvalidSessionID    = errors.New("invalid session ID")
	ErrInvalidEventType    = errors.New("invalid event type")
	ErrInvalidPlatform     = errors.New("invalid share platform")
	ErrInvalidReportReason = errors.New("invalid report reason")
	ErrContentTooLong      = errors.New("content exceeds maximum length")
	ErrContentEmpty        = errors.New("content cannot be empty")

	// State errors
	ErrAlreadyLiked      = errors.New("already liked")
	ErrNotLiked          = errors.New("not liked")
	ErrAlreadyBookmarked = errors.New("already bookmarked")
	ErrNotBookmarked     = errors.New("not bookmarked")
	ErrAlreadyReported   = errors.New("already reported")
	ErrCommentDeleted    = errors.New("comment has been deleted")

	// Rate limiting
	ErrRateLimitExceeded = errors.New("rate limit exceeded")
	ErrTooManyRequests   = errors.New("too many requests")

	// Internal errors
	ErrInternalError = errors.New("internal server error")
	ErrDatabaseError = errors.New("database error")
	ErrCacheError    = errors.New("cache error")
	ErrNATSError     = errors.New("message queue error")
)

// ToConnectError converts a domain error to a connect error with appropriate code
func ToConnectError(err error) *connect.Error {
	if err == nil {
		return nil
	}

	// Check for specific error types
	switch {
	// Not found errors
	case errors.Is(err, ErrVideoNotFound),
		errors.Is(err, ErrCommentNotFound),
		errors.Is(err, ErrViewNotFound),
		errors.Is(err, ErrBookmarkNotFound):
		return connect.NewError(connect.CodeNotFound, err)

	// Permission errors
	case errors.Is(err, ErrAccessDenied),
		errors.Is(err, ErrForbidden),
		errors.Is(err, ErrNotOwner):
		return connect.NewError(connect.CodePermissionDenied, err)

	// Authentication errors
	case errors.Is(err, ErrUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, err)

	// Validation errors
	case errors.Is(err, ErrInvalidInput),
		errors.Is(err, ErrInvalidVideoID),
		errors.Is(err, ErrInvalidCommentID),
		errors.Is(err, ErrInvalidUserID),
		errors.Is(err, ErrInvalidSessionID),
		errors.Is(err, ErrInvalidEventType),
		errors.Is(err, ErrInvalidPlatform),
		errors.Is(err, ErrInvalidReportReason),
		errors.Is(err, ErrContentTooLong),
		errors.Is(err, ErrContentEmpty):
		return connect.NewError(connect.CodeInvalidArgument, err)

	// State/precondition errors
	case errors.Is(err, ErrAlreadyLiked),
		errors.Is(err, ErrNotLiked),
		errors.Is(err, ErrAlreadyBookmarked),
		errors.Is(err, ErrNotBookmarked),
		errors.Is(err, ErrAlreadyReported),
		errors.Is(err, ErrCommentDeleted):
		return connect.NewError(connect.CodeFailedPrecondition, err)

	// Rate limiting
	case errors.Is(err, ErrRateLimitExceeded),
		errors.Is(err, ErrTooManyRequests):
		return connect.NewError(connect.CodeResourceExhausted, err)

	// Internal errors
	case errors.Is(err, ErrInternalError),
		errors.Is(err, ErrDatabaseError),
		errors.Is(err, ErrCacheError),
		errors.Is(err, ErrNATSError):
		return connect.NewError(connect.CodeInternal, err)

	default:
		// Check if it's already a connect error
		var connectErr *connect.Error
		if errors.As(err, &connectErr) {
			return connectErr
		}
		return connect.NewError(connect.CodeInternal, err)
	}
}

// NewNotFoundError creates a not found error
func NewNotFoundError(message string) *connect.Error {
	return connect.NewError(connect.CodeNotFound, errors.New(message))
}

// NewInvalidArgumentError creates an invalid argument error
func NewInvalidArgumentError(message string) *connect.Error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(message))
}

// NewPermissionDeniedError creates a permission denied error
func NewPermissionDeniedError(message string) *connect.Error {
	return connect.NewError(connect.CodePermissionDenied, errors.New(message))
}

// NewUnauthenticatedError creates an unauthenticated error
func NewUnauthenticatedError(message string) *connect.Error {
	return connect.NewError(connect.CodeUnauthenticated, errors.New(message))
}

// NewInternalError creates an internal error
func NewInternalError(message string) *connect.Error {
	return connect.NewError(connect.CodeInternal, errors.New(message))
}

// NewFailedPreconditionError creates a failed precondition error
func NewFailedPreconditionError(message string) *connect.Error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(message))
}

// NewResourceExhaustedError creates a resource exhausted error
func NewResourceExhaustedError(message string) *connect.Error {
	return connect.NewError(connect.CodeResourceExhausted, errors.New(message))
}
