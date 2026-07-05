package errutil

import (
	"errors"

	"connectrpc.com/connect"
)

// Common error definitions
var (
	ErrVideoNotFound        = errors.New("video not found")
	ErrVideoNotReady        = errors.New("video not ready for playback")
	ErrVideoAccessDenied    = errors.New("access denied to video")
	ErrVideoDeleted         = errors.New("video has been deleted")
	ErrVideoProcessingError = errors.New("video processing failed")

	ErrUploadNotFound         = errors.New("upload session not found")
	ErrUploadExpired          = errors.New("upload session has expired")
	ErrUploadAlreadyConfirmed = errors.New("upload already confirmed")
	ErrUploadInProgress       = errors.New("upload still in progress")

	ErrInvalidFileType    = errors.New("invalid file type")
	ErrInvalidContentType = errors.New("invalid content type")
	ErrFileTooLarge       = errors.New("file size exceeds maximum allowed")

	ErrSoundNotFound = errors.New("sound not found")

	ErrUnauthorized  = errors.New("unauthorized")
	ErrForbidden     = errors.New("forbidden")
	ErrInvalidInput  = errors.New("invalid input")
	ErrInternalError = errors.New("internal server error")
)

// ToConnectError converts a domain error to a connect error with appropriate code
func ToConnectError(err error) *connect.Error {
	if err == nil {
		return nil
	}

	// Check for specific error types
	switch {
	case errors.Is(err, ErrVideoNotFound),
		errors.Is(err, ErrUploadNotFound),
		errors.Is(err, ErrSoundNotFound):
		return connect.NewError(connect.CodeNotFound, err)

	case errors.Is(err, ErrVideoAccessDenied),
		errors.Is(err, ErrForbidden):
		return connect.NewError(connect.CodePermissionDenied, err)

	case errors.Is(err, ErrUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, err)

	case errors.Is(err, ErrVideoNotReady),
		errors.Is(err, ErrVideoDeleted),
		errors.Is(err, ErrUploadExpired),
		errors.Is(err, ErrUploadAlreadyConfirmed),
		errors.Is(err, ErrUploadInProgress):
		return connect.NewError(connect.CodeFailedPrecondition, err)

	case errors.Is(err, ErrInvalidFileType),
		errors.Is(err, ErrInvalidContentType),
		errors.Is(err, ErrFileTooLarge),
		errors.Is(err, ErrInvalidInput):
		return connect.NewError(connect.CodeInvalidArgument, err)

	case errors.Is(err, ErrVideoProcessingError):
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
