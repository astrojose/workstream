package apperr

import (
	"errors"
	"fmt"
)

type Code string

const (
	Internal Code = "INTERNAL_ERROR"
	Git      Code = "GIT_ERROR"
	Invalid  Code = "INVALID_INPUT"
	Missing  Code = "NOT_FOUND"
	Exists   Code = "ALREADY_EXISTS"
	Lease    Code = "LEASE_CONFLICT"
	Dirty    Code = "DIRTY_WORKTREE"
)

type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details"`
}

func (e *Error) Error() string { return e.Message }

func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func From(err error) *Error {
	var failure *Error
	if errors.As(err, &failure) {
		return failure
	}
	return New(Internal, "%s", err)
}

func (e *Error) ExitCode() int {
	switch e.Code {
	case Invalid:
		return 2
	case Missing:
		return 3
	case Exists:
		return 4
	case Lease:
		return 5
	case Dirty:
		return 6
	default:
		return 1
	}
}
