/*
Copyright 2026 The Dapr Authors
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package utils

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resetListener resets the first connections it accepts, after the client
// started to send its request, and hands the others to the server.
type resetListener struct {
	net.Listener
	resets   int32
	accepted atomic.Int32
}

func (l *resetListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.accepted.Add(1) > l.resets {
			return conn, nil
		}
		_, _ = conn.Read(make([]byte, 1))
		// Close sends RST instead of FIN when linger is 0.
		_ = conn.(*net.TCPConn).SetLinger(0)
		_ = conn.Close()
	}
}

func startServer(t *testing.T, resets int32) (string, *resetListener) {
	t.Helper()

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(w, r.Body)
	}))
	l := &resetListener{Listener: srv.Listener, resets: resets}
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)

	InitHTTPClient(false)
	t.Cleanup(httpClient.CloseIdleConnections)

	return srv.URL, l
}

func TestResetOnNewConnection(t *testing.T) {
	t.Run("POST is sent again", func(t *testing.T) {
		url, l := startServer(t, 2)
		body, status, err := HTTPPostWithStatus(url, []byte("hello"))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, status)
		assert.Equal(t, "hello", string(body))
		assert.Equal(t, int32(3), l.accepted.Load())
	})

	t.Run("POST with a large body is sent again in full", func(t *testing.T) {
		url, _ := startServer(t, 1)
		data := make([]byte, 4<<20)
		resp, err := HTTPPostRaw(url, "", data)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Len(t, body, len(data))
	})

	t.Run("GET is sent again", func(t *testing.T) {
		url, l := startServer(t, 1)
		_, status, err := HTTPGetWithStatus(url)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, status)
		assert.Equal(t, int32(2), l.accepted.Load())
	})

	t.Run("a reset on every attempt is returned", func(t *testing.T) {
		url, l := startServer(t, 1000)
		_, err := HTTPPost(url, nil)
		require.Error(t, err)
		assert.Equal(t, int32(maxRequestAttempts), l.accepted.Load())
	})
}

func TestRefusedConnectionIsNotRetried(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	InitHTTPClient(false)

	start := time.Now()
	_, err = HTTPPost(addr, nil)
	require.Error(t, err)
	assert.Less(t, time.Since(start), resetRetryDelay)
}

func TestDialTimeoutIsRetried(t *testing.T) {
	url, l := startServer(t, 0)

	transport := httpClient.Transport.(*http.Transport)
	dial := transport.DialContext
	var dials atomic.Int32
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) == 1 {
			return nil, &net.OpError{Op: "dial", Net: network, Err: os.ErrDeadlineExceeded}
		}
		return dial(ctx, network, addr)
	}

	_, err := HTTPPost(url, nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), dials.Load())
	assert.Equal(t, int32(1), l.accepted.Load(), "the server must get the request once")
}

func TestIdleConnectionIsNotReused(t *testing.T) {
	url, l := startServer(t, 0)

	for range 2 {
		_, err := HTTPPost(url, nil)
		require.NoError(t, err)
	}
	assert.Equal(t, int32(1), l.accepted.Load(), "back-to-back requests must share a connection")

	time.Sleep(idleConnTimeout + 500*time.Millisecond)
	_, err := HTTPGet(url)
	require.NoError(t, err)
	assert.Equal(t, int32(2), l.accepted.Load())
}
