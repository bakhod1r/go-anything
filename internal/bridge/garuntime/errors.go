package garuntime

import (
	"errors"
	"fmt"
)

// Error is a typed error a port returns to mimic an exception of the original.
// Type is compared with the recorded exception type.
type Error struct {
	Type string
	Msg  string
}

func (e *Error) Error() string { return e.Type + ": " + e.Msg }

// Errorf returns an *Error of the given type.
func Errorf(typ, format string, args ...any) *Error {
	return &Error{Type: typ, Msg: fmt.Sprintf(format, args...)}
}

// Unported is what every stub returns until it is ported.
func Unported(name string) error {
	return &Error{Type: "Unported", Msg: name + " is not ported yet"}
}

// errorType reports the exception type of err: its Type when it is an *Error
// and "Error" otherwise.
func errorType(err error) (typ, msg string) {
	var ge *Error
	if errors.As(err, &ge) {
		return ge.Type, ge.Msg
	}
	return "Error", err.Error()
}
