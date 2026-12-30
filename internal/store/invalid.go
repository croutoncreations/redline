package store

import "fmt"

type invalidError struct{ error }

func (invalidError) Is(target error) bool { return target == ErrInvalid }

// Invalid is an error refusing the caller's input. It matches ErrInvalid, so the
// API answers 400 whatever the message says, and the message is left as written.
func Invalid(format string, args ...any) error {
	return invalidError{fmt.Errorf(format, args...)}
}
