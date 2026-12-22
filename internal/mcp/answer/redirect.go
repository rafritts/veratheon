package answer

import "errors"

// Redirect marks an argument error whose refusing code knows the call the
// caller wanted, so the refusal's fix: line is that call. Once,
// look at=queues/vetting was refused with a sentence naming queue op=read
// queue=vetting and then a fix: line of look's stock example, which had
// nothing to do with it. A stock example of the op is the fix only when
// the refusal is about how the op was called; a well-formed argument that
// names the wrong kind of thing is redirected instead.
func Redirect(err error, fix Call) error { return redirected{err, fix} }

// Redirected is the call an error was redirected to, if it was.
func Redirected(err error) (Call, bool) {
	var r redirected
	if errors.As(err, &r) {
		return r.fix, true
	}
	return Call{}, false
}

type redirected struct {
	error
	fix Call
}

func (r redirected) Unwrap() error { return r.error }
