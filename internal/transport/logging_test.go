package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestErrorAttrOmitsUntrustedMessages(t *testing.T) {
	for _, tc := range []struct {
		err        error
		key, value string
	}{
		{fmt.Errorf("private: %w", context.Canceled), "error", context.Canceled.Error()},
		{errors.Join(errors.New("private"), context.DeadlineExceeded), "error", context.DeadlineExceeded.Error()},
		{&net.OpError{Op: "private", Err: os.ErrDeadlineExceeded}, "error", "network timeout"},
		{&net.OpError{Op: "private", Err: syscall.ECONNREFUSED}, "error", syscall.ECONNREFUSED.Error()},
		{fmt.Errorf("private: %w", &net.DNSError{Name: "private"}), "error_type", "*net.DNSError"},
	} {
		attr := ErrorAttr(tc.err)
		if attr.Key != tc.key || attr.Value.String() != tc.value {
			t.Errorf("%T: got %v, want %s=%s", tc.err, attr, tc.key, tc.value)
		}
	}
}
