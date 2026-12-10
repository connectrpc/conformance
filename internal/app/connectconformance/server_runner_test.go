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

package connectconformance

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/conformance/internal"
	"connectrpc.com/conformance/internal/app/connectconformance/testsuites"
	conformancev1 "connectrpc.com/conformance/internal/gen/proto/go/connectrpc/conformance/v1"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/testing/protocmp"
)

func TestRunTestCasesForServer(t *testing.T) {
	t.Parallel()

	var svrResponseBuf bytes.Buffer
	svrResponse := &conformancev1.ServerCompatResponse{
		Host: "127.0.0.1",
		Port: 12345,
	}
	err := internal.WriteDelimitedMessage(&svrResponseBuf, svrResponse)
	require.NoError(t, err)
	svrResponseData := svrResponseBuf.Bytes()

	svrInstance := serverInstance{
		protocol:    conformancev1.Protocol_PROTOCOL_GRPC_WEB,
		httpVersion: conformancev1.HTTPVersion_HTTP_VERSION_1,
		useTLS:      false,
	}
	var expectedSvrReqBuf bytes.Buffer
	err = internal.WriteDelimitedMessage(&expectedSvrReqBuf, &conformancev1.ServerCompatRequest{
		Protocol:            conformancev1.Protocol_PROTOCOL_GRPC_WEB,
		HttpVersion:         conformancev1.HTTPVersion_HTTP_VERSION_1,
		UseTls:              false,
		ClientTlsCert:       nil,
		MessageReceiveLimit: 200 * 1024,
	})
	require.NoError(t, err)
	expectedSvrReqData := expectedSvrReqBuf.Bytes()

	testCaseData := []*conformancev1.TestCase{
		{
			Request: &conformancev1.ClientCompatRequest{
				TestName: "TestSuite1/testcase1",
			},
			ExpectedResponse: &conformancev1.ClientResponseResult{
				Payloads: []*conformancev1.ConformancePayload{{Data: []byte("data")}},
			},
		},
		{
			Request: &conformancev1.ClientCompatRequest{
				TestName: "TestSuite1/testcase2",
			},
			ExpectedResponse: &conformancev1.ClientResponseResult{
				Payloads: []*conformancev1.ConformancePayload{{Data: []byte("data")}},
			},
		},
		{
			Request: &conformancev1.ClientCompatRequest{
				TestName: "TestSuite2/testcase1",
			},
			ExpectedResponse: &conformancev1.ClientResponseResult{
				Error: &conformancev1.Error{
					Code:    conformancev1.Code_CODE_ABORTED,
					Message: new("ruh roh"),
				},
			},
		},
		{
			Request: &conformancev1.ClientCompatRequest{
				TestName: "TestSuite2/testcase2",
			},
			ExpectedResponse: &conformancev1.ClientResponseResult{
				Payloads: []*conformancev1.ConformancePayload{{Data: []byte("data")}},
			},
		},
	}

	requests := make([]*conformancev1.ClientCompatRequest, len(testCaseData))
	responses := make([]*conformancev1.ClientCompatResponse, len(testCaseData))
	for i, testCase := range testCaseData {
		requests[i] = proto.Clone(testCase.Request).(*conformancev1.ClientCompatRequest) //nolint:errcheck,forcetypeassert
		requests[i].Host = svrResponse.Host
		requests[i].Port = svrResponse.Port
		requests[i].ServerTlsCert = svrResponse.PemCert

		if i == 2 {
			responses[i] = &conformancev1.ClientCompatResponse{
				TestName: testCase.Request.TestName,
				Result: &conformancev1.ClientCompatResponse_Error{
					Error: &conformancev1.ClientErrorResult{
						Message: "whoopsy daisy",
					},
				},
			}
		} else {
			responses[i] = &conformancev1.ClientCompatResponse{
				TestName: testCase.Request.TestName,
				Result: &conformancev1.ClientCompatResponse_Response{
					Response: testCase.ExpectedResponse,
				},
			}
		}
	}

	testCases := []struct {
		name              string
		isReferenceServer bool
		websocket         bool
		svrFailsToStart   bool
		svrNoResponse     bool // server sends no response, then stops some time after abort
		svrErrorReader    io.Reader
		clientCloseAfter  int // close client after num responses read
		svrKillAfter      int // kill server process after num requests sent to client

		expectResults map[string]bool
	}{
		{
			name: "normal",
			expectResults: map[string]bool{
				"TestSuite1/testcase1": true,
				"TestSuite1/testcase2": true,
				"TestSuite2/testcase1": false,
				"TestSuite2/testcase2": true,
			},
		},
		{
			name:              "server sends sideband info",
			isReferenceServer: true,
			svrErrorReader: strings.NewReader(strings.Join([]string{
				"TestSuite1/testcase1: server didn't like this request",
				"This line is ignored because it doesn't look right",
				"Blah:Blah/blah: ignored because this isn't a valid test case name",
			}, "\n")),
			expectResults: map[string]bool{
				"TestSuite1/testcase1": false, // error due to sideband info
				"TestSuite1/testcase2": true,
				"TestSuite2/testcase1": false,
				"TestSuite2/testcase2": true,
			},
		},
		{
			name:      "websocket",
			websocket: true,
			expectResults: map[string]bool{
				"TestSuite1/testcase1": true,
				"TestSuite1/testcase2": true,
				"TestSuite2/testcase1": false,
				"TestSuite2/testcase2": true,
			},
		},
		{
			name:            "server fails to start",
			svrFailsToStart: true,
			expectResults: map[string]bool{
				"TestSuite1/testcase1": false,
				"TestSuite1/testcase2": false,
				"TestSuite2/testcase1": false,
				"TestSuite2/testcase2": false,
			},
		},
		{
			name:          "server sends no response",
			svrNoResponse: true,
			expectResults: map[string]bool{
				"TestSuite1/testcase1": false,
				"TestSuite1/testcase2": false,
				"TestSuite2/testcase1": false,
				"TestSuite2/testcase2": false,
			},
		},
		{
			name:         "server crashes",
			svrKillAfter: 1,
			expectResults: map[string]bool{
				"TestSuite1/testcase1": true,
				"TestSuite1/testcase2": false, // rest fail due to server crash
				"TestSuite2/testcase1": false,
				"TestSuite2/testcase2": false,
			},
		},
		{
			name:             "client crashes",
			clientCloseAfter: 2,
			expectResults: map[string]bool{
				"TestSuite1/testcase1": true,
				"TestSuite1/testcase2": true,
				"TestSuite2/testcase1": false, // rest fail due to client crash
				"TestSuite2/testcase2": false,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, len(requests), &testTrie{}, &testTrie{}, nil)

			testCaseData, requests, expectedSvrReqData := testCaseData, requests, expectedSvrReqData
			if testCase.websocket {
				// One WebSocket test case turns WebSocket on for the server.
				testCaseData, requests = slices.Clone(testCaseData), slices.Clone(requests)
				testCaseData[0], requests[0] = proto.CloneOf(testCaseData[0]), proto.CloneOf(requests[0])
				testCaseData[0].Request.UseWebsocket = true
				requests[0].UseWebsocket = true
				var buf bytes.Buffer
				err := internal.WriteDelimitedMessage(&buf, &conformancev1.ServerCompatRequest{
					Protocol:                svrInstance.protocol,
					HttpVersion:             svrInstance.httpVersion,
					MessageReceiveLimit:     200 * 1024,
					UseWebsocket:            true,
					WebsocketAllowedHeaders: webSocketAllowedHeaders(true),
				})
				require.NoError(t, err)
				expectedSvrReqData = buf.Bytes()
			}

			var procAddr atomic.Pointer[process] // populated when server process created
			var actualSvrRequest bytes.Buffer
			var svrProcess processStarter
			switch {
			case testCase.svrFailsToStart:
				svrProcess = newStillbornProcess(&actualSvrRequest, strings.NewReader("oops"), strings.NewReader("oops"))
			case testCase.svrNoResponse:
				svrProcess = newSlowToStopProcess(&actualSvrRequest, strings.NewReader(""), strings.NewReader(""))
			default:
				svrProcess = newFakeProcess(&actualSvrRequest, bytes.NewReader(svrResponseData), testCase.svrErrorReader)
			}
			hookedProcess := func(ctx context.Context, pipeStderr bool) (*process, error) {
				proc, err := svrProcess(ctx, pipeStderr)
				// capture the process when it is created, so we have a way to kill it
				// after a certain amount of request messages are written.
				if err == nil && !procAddr.CompareAndSwap(nil, proc) {
					return nil, errors.New("process already created!?")
				}
				return proc, err
			}

			var client fakeClient
			expectedRequests := requests
			if testCase.svrKillAfter > 0 {
				client.requestHook = func() {
					procAddr.Load().abort()
				}
				client.requestHookCount = testCase.svrKillAfter
				expectedRequests = requests[:testCase.svrKillAfter]
			}
			// runner adds headers
			copyOfRequests := make([]*conformancev1.ClientCompatRequest, len(expectedRequests))
			for i, req := range expectedRequests {
				req = proto.Clone(req).(*conformancev1.ClientCompatRequest) //nolint:errcheck,forcetypeassert
				req.RequestHeaders = append(
					req.RequestHeaders,
					&conformancev1.Header{Name: "x-test-case-name", Value: []string{req.TestName}},
				)
				// more are set for reference server
				if testCase.isReferenceServer {
					// we didn't set these above in request definition, so they're all zero/unspecified
					req.RequestHeaders = append(
						req.RequestHeaders,
						&conformancev1.Header{Name: "x-expect-http-version", Value: []string{"0"}},
						&conformancev1.Header{Name: "x-expect-http-method", Value: []string{"POST"}},
						&conformancev1.Header{Name: "x-expect-protocol", Value: []string{"0"}},
						&conformancev1.Header{Name: "x-expect-codec", Value: []string{"0"}},
						&conformancev1.Header{Name: "x-expect-compression", Value: []string{"0"}},
						&conformancev1.Header{Name: "x-expect-tls", Value: []string{"false"}},
					)
				}
				copyOfRequests[i] = req
			}
			expectedRequests = copyOfRequests

			responsesToSend := responses
			if testCase.clientCloseAfter > 0 {
				if len(expectedRequests) > testCase.clientCloseAfter {
					expectedRequests = expectedRequests[:testCase.clientCloseAfter]
				}
				responsesToSend = responses[:testCase.clientCloseAfter]
			}
			client.responses = make(map[string]*conformancev1.ClientCompatResponse, len(responsesToSend))
			for _, resp := range responsesToSend {
				client.responses[resp.TestName] = resp
			}

			runTestCasesForServer(
				context.Background(),
				!testCase.isReferenceServer,
				testCase.isReferenceServer,
				svrInstance,
				referenceServerName,
				testCaseData,
				nil,
				nil,
				hookedProcess,
				discardPrinter{},
				discardPrinter{},
				results,
				&client,
				nil,
				false,
			)

			// The server has stopped by the time the runner returns.
			proc, ok := procAddr.Load().processController.(interface{ tryResult() (bool, error) })
			require.True(t, ok)
			done, _ := proc.tryResult()
			assert.True(t, done, "server process still running")

			if testCase.svrFailsToStart || testCase.svrNoResponse {
				assert.Empty(t, client.actualRequests)
			} else {
				assert.Empty(t, cmp.Diff(expectedRequests, client.actualRequests, protocmp.Transform()))
			}

			assert.Empty(t, cmp.Diff(expectedSvrReqData, actualSvrRequest.Bytes()))

			actualResults := func() map[string]bool {
				res := map[string]bool{}
				results.mu.Lock()
				defer results.mu.Unlock()
				results.processSidebandInfoLocked()
				for name, outcome := range results.outcomes {
					res[name] = outcome.actualFailure == nil
				}
				return res
			}()
			assert.Empty(t, cmp.Diff(testCase.expectResults, actualResults))
		})
	}
}

func TestWebSocketAllowedHeaders(t *testing.T) {
	t.Parallel()
	assert.Empty(t, webSocketAllowedHeaders(false))
	allowedHeaders := webSocketAllowedHeaders(true)

	// Every request header that a test case sends over WebSocket must be listed.
	testSuiteData, err := testsuites.LoadTestSuites()
	require.NoError(t, err)
	allSuites, err := parseTestSuites(testSuiteData)
	require.NoError(t, err)
	for _, suite := range allSuites {
		if len(suite.RelevantProtocols) > 0 && !suite.ReliesOnWebsocket {
			continue
		}
		for _, testCase := range suite.TestCases {
			for _, header := range testCase.Request.RequestHeaders {
				assert.Contains(t, allowedHeaders, strings.ToLower(header.Name), testCase.Request.TestName)
			}
		}
	}
}

// fakeProcess is a process starter that represents a fictitious process
// that is runs until the stop method is called.
type fakeProcess struct {
	mu           sync.Mutex
	done         bool
	err          error
	atEndActions []func(error)
}

func newFakeProcess(stdin io.Writer, stdout, stderr io.Reader) processStarter {
	return func(_ context.Context, _ bool) (*process, error) {
		proc := &fakeProcess{}
		return &process{
			processController: proc,
			stdin:             &procWriter{w: stdin, proc: proc},
			stdout:            &procReader{r: stdout, proc: proc},
			// Allow stderr to be fully consumed, just in case we try to kill
			// the server process before we've read all sideband info.
			stderr: stderr,
		}, nil
	}
}

func newStillbornProcess(stdin io.Writer, stdout, stderr io.Reader) processStarter {
	return func(_ context.Context, _ bool) (*process, error) {
		proc := &fakeProcess{}
		stdout = &hookReader{
			r:    stdout,
			hook: proc.abort,
		}
		return &process{
			processController: proc,
			stdin:             &procWriter{w: stdin, proc: proc},
			stdout:            &procReader{r: stdout, proc: proc},
			stderr:            &procReader{r: stderr, proc: proc},
		}, nil
	}
}

// slowToStopProcess is a fakeProcess that, like a real process sent SIGTERM,
// stops some time after abort is called rather than during it.
type slowToStopProcess struct {
	*fakeProcess
}

func newSlowToStopProcess(stdin io.Writer, stdout, stderr io.Reader) processStarter {
	return func(_ context.Context, _ bool) (*process, error) {
		proc := slowToStopProcess{&fakeProcess{}}
		return &process{
			processController: proc,
			stdin:             &procWriter{w: stdin, proc: proc.fakeProcess},
			stdout:            &procReader{r: stdout, proc: proc.fakeProcess},
			stderr:            stderr,
		}, nil
	}
}

func (s slowToStopProcess) abort() {
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.fakeProcess.abort()
	}()
}

func (f *fakeProcess) stop(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done {
		return
	}
	f.done = true
	f.err = err
	for _, fn := range f.atEndActions {
		fn(err)
	}
	f.atEndActions = nil
}

func (f *fakeProcess) tryResult() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.done, f.err
}

func (f *fakeProcess) result() error {
	ch := make(chan struct{})
	f.whenDone(func(_ error) { close(ch) })
	<-ch
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeProcess) abort() {
	f.stop(errors.New("process killed by call to abort"))
}

func (f *fakeProcess) whenDone(action func(error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done {
		action(f.err)
	}
	f.atEndActions = append(f.atEndActions, action)
}

// procWriter delegates to the given writer but will instead
// immediately return an error if the given process has stopped.
type procWriter struct {
	w      io.Writer
	proc   *fakeProcess
	closed atomic.Bool
}

func (p *procWriter) Write(data []byte) (n int, err error) {
	if p.closed.Load() {
		return 0, errors.New("closed")
	}
	if done, _ := p.proc.tryResult(); done {
		return 0, errors.New("closed")
	}
	return p.w.Write(data)
}

func (p *procWriter) Close() error {
	p.closed.Store(true)
	return nil
}

// procReader delegates to the given reader but will instead
// immediately return an error if the given process has stopped.
type procReader struct {
	r      io.Reader
	proc   *fakeProcess
	closed atomic.Bool
}

func (p *procReader) Read(data []byte) (n int, err error) {
	if p.closed.Load() {
		return 0, io.EOF
	}
	if done, _ := p.proc.tryResult(); done {
		return 0, io.EOF
	}
	return p.r.Read(data)
}

func (p *procReader) Close() error {
	p.closed.Store(true)
	return nil
}

// hookReader calls the given hook function upon reaching EOF.
type hookReader struct {
	r    io.Reader
	hook func()
}

func (h *hookReader) Read(data []byte) (n int, err error) {
	n, err = h.r.Read(data)
	if err != nil && h.hook != nil {
		h.hook()
		// don't run hook 2x
		h.hook = nil
	}
	return n, err
}

// fakeClient immediately calls whenDone when responses that have been prepared
// in the responses field. If requestHookCount is greater than zero and requestHook
// is non-nil, requestHook will be invoked after sendRequest is called requestHookCount
// times.
type fakeClient struct {
	actualRequests   []*conformancev1.ClientCompatRequest
	responses        map[string]*conformancev1.ClientCompatResponse
	requestHookCount int
	requestHook      func()
}

func (f *fakeClient) sendRequest(req *conformancev1.ClientCompatRequest, whenDone func(string, *conformancev1.ClientCompatResponse, error)) error {
	if len(f.responses) == 0 {
		return errors.New("no more")
	}

	f.actualRequests = append(f.actualRequests, req)
	resp := f.responses[req.TestName]
	delete(f.responses, req.TestName)
	if resp != nil {
		whenDone(req.TestName, resp, nil)
	} else {
		whenDone(req.TestName, nil, errors.New("no configured response"))
	}

	f.requestHookCount--
	if f.requestHookCount == 0 && f.requestHook != nil {
		f.requestHook()
	}

	return nil
}

func (f *fakeClient) closeSend() {
	f.responses = nil
}

func (f *fakeClient) waitForResponses() error {
	return nil
}

func (f *fakeClient) isRunning() bool {
	return false
}

func (f *fakeClient) stop() {
}

type discardPrinter struct{}

func (d discardPrinter) Printf(_ string, _ ...any) {
}

func (d discardPrinter) PrefixPrintf(_, _ string, _ ...any) {
}
