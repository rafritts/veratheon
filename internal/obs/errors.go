package obs

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// Error is the only error type that may reach a handler. It pairs a Code
// with an operator-facing message and the cause it wraps.
//
// Msg is for maintainers reading logs. It must be content-free: say what
// failed, never what the user's terminal or file content was. Text meant for a
// caller is written where the answer is rendered, from the Code.
type Error struct {
	Code  Code
	Msg   string
	Cause error
	stack string
}

func (e *Error) Error() string {
	if e.Cause == nil {
		return fmt.Sprintf("%s: %s", e.Code, e.Msg)
	}
	return fmt.Sprintf("%s: %s: %v", e.Code, e.Msg, e.Cause)
}

func (e *Error) Unwrap() error { return e.Cause }

// Stack is where the error was first made, as "func file:line" lines.
func (e *Error) Stack() string { return e.stack }

// E makes an Error. The stack is captured here, so call E where the failure
// is noticed, not further up.
func E(code Code, msg string, cause error) *Error {
	return &Error{Code: code, Msg: msg, Cause: cause, stack: capture(2)}
}

// Ef is E with a formatted message. The arguments must be content-free.
func Ef(code Code, cause error, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...), Cause: cause, stack: capture(2)}
}

// CodeOf returns the code of the outermost Error in err's chain, OK for nil,
// and Internal for an error nobody gave a code to.
func CodeOf(err error) Code {
	if err == nil {
		return OK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return Internal
}

// Is reports whether any Error in err's chain has the given code.
func Is(err error, code Code) bool {
	for err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return false
		}
		if e.Code == code {
			return true
		}
		err = e.Cause
	}
	return false
}

// StackOf returns the deepest captured stack in err's chain: the place the
// failure was first noticed.
func StackOf(err error) string {
	stack := ""
	for err != nil {
		var e *Error
		if !errors.As(err, &e) {
			break
		}
		if e.stack != "" {
			stack = e.stack
		}
		err = e.Cause
	}
	return stack
}

func capture(skip int) string {
	pcs := make([]uintptr, 16)
	n := runtime.Callers(skip+1, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		f, more := frames.Next()
		if !strings.HasPrefix(f.Function, "runtime.") && !strings.HasPrefix(f.Function, "testing.") {
			fmt.Fprintf(&b, "%s %s:%d\n", f.Function, f.File, f.Line)
		}
		if !more {
			break
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
