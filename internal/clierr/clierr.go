// Package clierr defines the errors that xb reports to the user and the exit
// codes they map to.
package clierr

import (
	"errors"
	"fmt"
	"io"
)

// ExitCode is the process exit code of xb.
type ExitCode int

const (
	// ExitOK means the command succeeded.
	ExitOK ExitCode = 0
	// ExitError means the command failed for a reason not covered below.
	ExitError ExitCode = 1
	// ExitUsage means the command line is invalid or incomplete.
	ExitUsage ExitCode = 2
	// ExitAuth means there is no usable session or its credential is invalid.
	ExitAuth ExitCode = 3
	// ExitCheckFailed is reserved for checks that report problems.
	ExitCheckFailed ExitCode = 4
	// ExitConflict is reserved for sync conflicts.
	ExitConflict ExitCode = 5
)

// Error is an error with an exit code and extra lines printed after the
// message, such as the available choices and the command to run next.
type Error struct {
	Code    ExitCode
	Message string
	Lines   []string
	Err     error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// New returns an [Error] with code [ExitError].
func New(format string, args ...any) *Error {
	return &Error{Code: ExitError, Message: fmt.Sprintf(format, args...)}
}

// Usage returns an [Error] with code [ExitUsage].
func Usage(format string, args ...any) *Error {
	return &Error{Code: ExitUsage, Message: fmt.Sprintf(format, args...)}
}

// Auth returns an [Error] with code [ExitAuth].
func Auth(format string, args ...any) *Error {
	return &Error{Code: ExitAuth, Message: fmt.Sprintf(format, args...)}
}

// Wrap returns an [Error] with code [ExitError] whose message is msg followed
// by err.
func Wrap(err error, msg string) *Error {
	return &Error{Code: ExitError, Message: msg, Err: err}
}

// With appends lines to e and returns e.
func (e *Error) With(lines ...string) *Error {
	e.Lines = append(e.Lines, lines...)
	return e
}

// Run appends a "run: <cmd>" line to e and returns e.
func (e *Error) Run(cmd string) *Error {
	return e.With("run: " + cmd)
}

// Code returns the exit code for err.
func Code(err error) ExitCode {
	if err == nil {
		return ExitOK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ExitError
}

// Print writes err to w as "error: <message>" followed by its extra lines.
func Print(w io.Writer, err error) {
	fmt.Fprintf(w, "error: %s\n", err.Error())
	var e *Error
	if errors.As(err, &e) {
		for _, l := range e.Lines {
			fmt.Fprintln(w, l)
		}
	}
}
