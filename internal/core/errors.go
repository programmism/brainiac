// errors.go holds the sentinels an adapter needs to tell one kind of refusal
// from another. Without them every core error looks alike at the edge, and a
// caller's mistake comes back as "something broke".

package core

import "errors"

// ErrInvalidInput marks a refusal the caller caused by what it sent. An
// adapter answers it as a bad request and may show the message, which is
// written for whoever made the call.
var ErrInvalidInput = errors.New("invalid input")

// invalidInput carries its own wording while still matching ErrInvalidInput,
// so the message a caller reads is the one worth reading rather than a prefix
// chain.
type invalidInput struct{ msg string }

func (e invalidInput) Error() string { return e.msg }

func (e invalidInput) Is(target error) bool { return target == ErrInvalidInput }
