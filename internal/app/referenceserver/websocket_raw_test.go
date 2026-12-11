// Copyright 2023-2024 The Connect Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package referenceserver

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	conformancev1 "connectrpc.com/conformance/internal/gen/proto/go/connectrpc/conformance/v1"
	"connectrpc.com/conformance/internal/wsframe"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckClientClose(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name     string
		expected []uint32
		code     int
		problem  string
	}{
		{
			// No close reason is required, so none is checked.
			name:     "expected code",
			expected: []uint32{3102},
			code:     3102,
		},
		{
			name:     "unexpected code",
			expected: []uint32{3102},
			code:     3103,
			problem:  "client closed the connection with code 3103; expected one of [3102]",
		},
		{
			// A browser closes with 1002 or 1007 itself.
			name:     "browser code",
			expected: []uint32{3102, 1007, 1002},
			code:     1007,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.problem, checkClientClose(testCase.expected, testCase.code))
		})
	}
}

func TestWriteRawWebSocketResponse_EchoesClientClose(t *testing.T) {
	t.Parallel()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	client, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	server, err := listener.Accept()
	require.NoError(t, err)

	conn := &wsServerConn{Conn: server, reader: server}
	conn.watcher = wsframe.NewMessageWatcher(conn.observeClientMessage)
	conn.sent = wsframe.NewMessageWatcher(conn.observeServerMessage)
	writer := &wsRawWriter{
		conn: conn,
		raw:  &conformancev1.RawWebSocketResponse{ExpectedClientCloseCodes: []uint32{3102}},
	}
	writeRawWebSocketResponse(context.WithValue(t.Context(), wsRawResponseKey{}, writer))

	_, err = client.Write(wsframe.CloseFrame(3102, "", true))
	require.NoError(t, err)
	require.NoError(t, client.SetReadDeadline(time.Now().Add(2*time.Second)))
	// The server answers with a Close frame, then ends the connection.
	received, err := io.ReadAll(client)
	require.NoError(t, err)
	assert.Equal(t, wsframe.CloseFrame(3102, "", false), received)
}
