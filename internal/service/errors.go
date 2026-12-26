package service

import "fmt"

// Error is a refusal that the page and the command line explain to the
// operator. Any other error from this package is a failure of patcc itself,
// such as a stored file that cannot be written, or of Pat, such as an answer of
// 500.
type Error struct{ Code, Msg string }

func (e *Error) Error() string { return e.Msg }

// refuse returns an *Error. The codes are "not_found", "invalid", "name_taken",
// "serial_in_use", "port_busy", "needs_confirm", "pat_unreachable",
// "pat_refused", "pat_session" and "no_hamlib".
func refuse(code, format string, args ...any) error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}
