package main

import (
	"errors"
	"fmt"
	"net/url"
	"testing"
)

func TestBridgeDebugDetails(t *testing.T) {
	cause := errors.New("dial tcp 192.168.1.133:80: host unreachable")
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "wrapped network error",
			err: fmt.Errorf("get request: %w", &url.Error{
				Op: "Get", URL: "http://192.168.1.133/api/pairing-key/groups", Err: cause,
			}),
			want: `get request: Get "http://192.168.1.133": dial tcp 192.168.1.133:80: host unreachable`,
		},
		{
			name: "malformed URL",
			err:  &url.Error{Op: "parse", URL: "http://bad host/api/pairing-key/lights", Err: errors.New("invalid host")},
			want: `parse "[bridge URL omitted]": invalid host`,
		},
		{
			name: "non-URL error",
			err:  errors.New("bridge error: unauthorized user"),
			want: "bridge error: unauthorized user",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := bridgeDebugDetails(tc.err); got != tc.want {
				t.Errorf("bridgeDebugDetails() = %q, want %q", got, tc.want)
			}
		})
	}
}
