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

package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dapr/components-contrib/state"
	"github.com/dapr/dapr/tests/integration/framework"
	"github.com/dapr/dapr/tests/integration/framework/client"
	procdaprd "github.com/dapr/dapr/tests/integration/framework/process/daprd"
	prochttp "github.com/dapr/dapr/tests/integration/framework/process/http"
	"github.com/dapr/dapr/tests/integration/suite"
)

func init() {
	suite.Register(new(multiprojection))
}

type multiprojection struct {
	daprd *procdaprd.Daprd
}

func (o *multiprojection) Setup(t *testing.T) []framework.Option {
	newHTTPServer := func() *prochttp.HTTP {
		handler := http.NewServeMux()
		var msgs sync.Map

		handler.HandleFunc("/test", func(w http.ResponseWriter, r *http.Request) {
			defer r.Body.Close()
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}

			var ce map[string]string
			if err := json.Unmarshal(b, &ce); err == nil {
				msgs.Store(ce["data"], true)
			}
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("ok"))
		})

		handler.HandleFunc("/getValue/{data}", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := msgs.Load(r.PathValue("data")); ok {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		return prochttp.New(t, prochttp.WithHandler(handler))
	}
	srv1 := newHTTPServer()

	o.daprd = procdaprd.New(t, procdaprd.WithAppID("outboxtest"), procdaprd.WithAppPort(srv1.Port()), procdaprd.WithResourceFiles(`
apiVersion: dapr.io/v1alpha1
kind: Component
metadata:
  name: mystore
spec:
  type: state.in-memory
  version: v1
  metadata:
  - name: outboxPublishPubsub
    value: "mypubsub"
  - name: outboxPublishTopic
    value: "test"
`,
		`
apiVersion: dapr.io/v1alpha1
kind: Component
metadata:
  name: 'mypubsub'
spec:
  type: pubsub.in-memory
  version: v1
`,
		`
apiVersion: dapr.io/v2alpha1
kind: Subscription
metadata:
  name: 'order'
spec:
  topic: 'test'
  routes:
    default: '/test'
  pubsubname: 'mypubsub'
scopes:
- outboxtest
`))

	return []framework.Option{
		framework.WithProcesses(srv1, o.daprd),
	}
}

func (o *multiprojection) Run(t *testing.T, ctx context.Context) {
	o.daprd.WaitUntilRunning(t, ctx)

	postURL := fmt.Sprintf("http://localhost:%d/v1.0/state/mystore/transaction", o.daprd.HTTPPort())
	projection := map[string]string{"outbox.projection": "true"}

	// Two projections in one transaction. Only key 1 has a saved value, so one
	// message is published. The in-memory pubsub cannot deliver two outbox
	// messages from one transaction.

	tr := stateTransactionRequestBody{
		Operations: []stateTransactionRequestBodyOperation{
			{Operation: "upsert", Request: state.SetRequest{Key: "1", Value: "a"}},
			{Operation: "upsert", Request: state.SetRequest{Key: "1", Value: "proj-a", Metadata: projection}},
			{Operation: "upsert", Request: state.SetRequest{Key: "2", Value: "proj-b", Metadata: projection}},
		},
	}

	b, err := json.Marshal(&tr)
	require.NoError(t, err)

	httpClient := client.HTTP(t)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, bytes.NewReader(b))
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, string(body))

	// The projection of key 1 is published.
	for _, data := range []string{"proj-a"} {
		assert.EventuallyWithT(t, func(c *assert.CollectT) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://localhost:%v/getValue/%s", o.daprd.AppPort(t), data), nil)
			require.NoError(c, err)
			resp, err := httpClient.Do(req)
			require.NoError(c, err)
			require.NoError(c, resp.Body.Close())
			assert.Equal(c, http.StatusOK, resp.StatusCode)
		}, time.Second*10, time.Millisecond*10)
	}

	// The saved values are the originals, not the projections.
	for key, want := range map[string]string{"1": "a"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://localhost:%d/v1.0/state/mystore/%s", o.daprd.HTTPPort(), key), nil)
		require.NoError(t, err)
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		val, err := strconv.Unquote(string(body))
		require.NoError(t, err)
		assert.Equal(t, want, val)
	}
}
