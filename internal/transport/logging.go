package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"syscall"
)

// ErrorAttr keeps known failure reasons without printing driver messages,
// which can contain credentials, query parameters or client addresses.
func ErrorAttr(err error) slog.Attr {
	for _, known := range []error{
		context.Canceled, context.DeadlineExceeded, io.ErrClosedPipe, net.ErrClosed,
		syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EPIPE,
	} {
		if errors.Is(err, known) {
			return slog.String("error", known.Error())
		}
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return slog.String("error", "network timeout")
	}
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
		err = cause
	}
	return slog.String("error_type", fmt.Sprintf("%T", err))
}
