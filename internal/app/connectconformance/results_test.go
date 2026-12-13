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
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/conformance/internal"
	conformancev1 "connectrpc.com/conformance/internal/gen/proto/go/connectrpc/conformance/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestResults_SetOutcome(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("foo/bar/1", false, nil)
	results.setOutcome("foo/bar/2", true, errors.New("fail"))
	results.setOutcome("foo/bar/3", false, errors.New("fail"))
	results.setOutcome("known-to-fail/1", false, nil)
	results.setOutcome("known-to-fail/2", true, errors.New("fail"))
	results.setOutcome("known-to-fail/3", false, errors.New("fail"))
	results.setOutcome("known-to-flake/1", false, nil)
	results.setOutcome("known-to-flake/2", true, errors.New("flake"))
	results.setOutcome("known-to-flake/3", false, errors.New("flake"))

	logger := &internal.SimplePrinter{}
	success := results.report(logger)
	require.False(t, success)
	lines := errorMessages(logger.Messages)
	require.Len(t, lines, 7)
	require.Equal(t, []string{
		"FAILED: foo/bar/2:\n\tfail\n",
		"FAILED: foo/bar/3:\n\tfail\n",
		"FAILED: known-to-fail/1 was expected to fail but did not\n",
		"FAILED: known-to-fail/2:\n\tfail\n",
		"INFO: known-to-fail/3 failed (as expected):\n\tfail\n",
		// since known-to-flake/1 is marked flaky, it is allowed to pass
		"FAILED: known-to-flake/2:\n\tflake\n",
		"INFO: known-to-flake/3 failed (as expected):\n\tflake\n",
	}, lines)
}

func TestResults_FailedToStart(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.failedToStart([]*conformancev1.TestCase{
		{Request: &conformancev1.ClientCompatRequest{TestName: "foo/bar/1"}},
		{Request: &conformancev1.ClientCompatRequest{TestName: "known-to-fail/1"}},
	}, errors.New("fail"))

	logger := &internal.SimplePrinter{}
	success := results.report(logger)
	require.False(t, success)
	lines := errorMessages(logger.Messages)
	require.Len(t, lines, 2)
	require.Equal(t, []string{
		"FAILED: foo/bar/1:\n\tfail\n",
		// Marked as failure even though expected to fail because it failed to start.
		"FAILED: known-to-fail/1:\n\tfail\n",
	}, lines)
}

func TestResults_FailRemaining(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("foo/bar/1", false, nil)
	results.setOutcome("known-to-fail/1", false, errors.New("fail"))
	results.failRemaining([]*conformancev1.TestCase{
		{Request: &conformancev1.ClientCompatRequest{TestName: "foo/bar/1"}},
		{Request: &conformancev1.ClientCompatRequest{TestName: "foo/bar/2"}},
		{Request: &conformancev1.ClientCompatRequest{TestName: "known-to-fail/1"}},
		{Request: &conformancev1.ClientCompatRequest{TestName: "known-to-fail/2"}},
	}, errors.New("something went wrong"))

	logger := &internal.SimplePrinter{}
	success := results.report(logger)
	require.False(t, success)
	lines := errorMessages(logger.Messages)
	require.Len(t, lines, 3)
	require.Equal(t, []string{
		"FAILED: foo/bar/2:\n\tsomething went wrong\n",
		"INFO: known-to-fail/1 failed (as expected):\n\tfail\n",
		// Marked as failure even though expected to fail because failRemaining is
		// used when a process under test dies (so this error is not due to lack of
		// conformance).
		"FAILED: known-to-fail/2:\n\tsomething went wrong\n",
	}, lines)
}

func TestResults_Failed(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.failed("foo/bar/1", &conformancev1.ClientErrorResult{Message: "fail"})
	results.failed("known-to-fail/1", &conformancev1.ClientErrorResult{Message: "fail"})

	logger := &internal.SimplePrinter{}
	success := results.report(logger)
	require.False(t, success)
	lines := errorMessages(logger.Messages)
	require.Len(t, lines, 2)
	require.Equal(t, []string{
		"FAILED: foo/bar/1:\n\tfail\n",
		"INFO: known-to-fail/1 failed (as expected):\n\tfail\n",
	}, lines)
}

func TestResults_Assert(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	payload1 := &conformancev1.ClientResponseResult{
		Payloads: []*conformancev1.ConformancePayload{
			{Data: []byte{0, 1, 2, 3, 4}},
		},
	}
	testCase1 := &conformancev1.TestCase{
		Request:          &conformancev1.ClientCompatRequest{TestName: "abc1"},
		ExpectedResponse: payload1,
	}
	payload2 := &conformancev1.ClientResponseResult{
		Error: &conformancev1.Error{
			Code:    conformancev1.Code_CODE_ABORTED,
			Message: new("oops"),
		},
	}
	testCase2 := &conformancev1.TestCase{
		Request:          &conformancev1.ClientCompatRequest{TestName: "abc2"},
		ExpectedResponse: payload2,
	}
	results.assert("foo/bar/1", testCase1, payload2)
	results.assert("foo/bar/2", testCase2, payload1)
	results.assert("foo/bar/3", testCase1, payload1)
	results.assert("foo/bar/4", testCase2, payload2)
	results.assert("known-to-fail/1", testCase1, payload2)
	results.assert("known-to-fail/2", testCase2, payload1)
	results.assert("known-to-fail/3", testCase1, payload1)
	results.assert("known-to-fail/4", testCase2, payload2)

	logger := &internal.SimplePrinter{}
	success := results.report(logger)
	require.False(t, success)
	lines := errorMessages(logger.Messages)
	require.Len(t, lines, 6)
	require.Contains(t, lines[0], "FAILED: foo/bar/1:\n\t")
	require.Contains(t, lines[1], "FAILED: foo/bar/2:\n\t")
	require.Contains(t, lines[2], "INFO: known-to-fail/1 failed (as expected):\n\t")
	require.Contains(t, lines[3], "INFO: known-to-fail/2 failed (as expected):\n\t")
	require.Equal(t, "FAILED: known-to-fail/3 was expected to fail but did not\n", lines[4])
	require.Equal(t, "FAILED: known-to-fail/4 was expected to fail but did not\n", lines[5])
}

func TestResults_Assert_ReportsAllErrors(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name             string
		expected, actual string
		expectedErrors   []string
	}{
		{
			name: "identical",
			expected: `{
				"response_headers": [
					{"name": "abc", "value": ["xyz","123"]}
				],
				"error": {
					"code": 5,
					"message": "foobar",
					"details": [
						{"@type":"/google.protobuf.Empty", "value":{}}
					]
				},
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "foo", "value": ["bar", "baz"]}
							],
							"timeout_ms": 12345,
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 123}
							]
						}
					}
				],
				"response_trailers": [
					{"name": "xyz", "value": ["value1"]}
				]
			}`,
		},
		{
			name: "superset request headers allowed",
			expected: `{
				"payloads": [
					{
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"request_info": {
							"request_headers": [
								{"name": "User-Agent", "value": ["blah blah blah"]},
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "case-does-not-matter-for-name", "value": ["value2"]},
								{"name": "Content-Type", "value": ["application/json"]}
							]
						}
					}
				]
			}`,
		},
		{
			name: "superset response headers allowed",
			expected: `{
				"response_headers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]},
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
			actual: `{
				"response_headers": [
					{"name": "User-Agent", "value": ["blah blah blah"]},
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]},
					{"name": "case-does-not-matter-for-name", "value": ["value2"]},
					{"name": "Content-Type", "value": ["application/json"]}
				]
			}`,
		},
		{
			name: "superset response trailers allowed",
			expected: `{
				"response_trailers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]},
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
			actual: `{
				"response_trailers": [
					{"name": "User-Agent", "value": ["blah blah blah"]},
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]},
					{"name": "case-does-not-matter-for-name", "value": ["value2"]},
					{"name": "Content-Type", "value": ["application/json"]}
				]
			}`,
		},
		{
			name: "response headers or trailers missing/misattributed",
			expected: `{
				"error": {"code": 5},
				"response_headers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]}
				],
				"response_trailers": [
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
			actual: `{
				"error": {"code": 5},
				"response_headers": [
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				],
				"response_trailers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]}
				]
			}`,
			expectedErrors: []string{
				`actual response headers missing "abc"`,
				`actual response headers missing "xyz"`,
				`actual response trailers missing "case-does-not-matter-for-name"`,
			},
		},
		{
			name: "response meta all in trailers allowed for error with trailers-only response",
			expected: `{
				"error": {"code": 5},
				"response_headers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]}
				],
				"response_trailers": [
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
			actual: `{
				"error": {"code": 5},
				"response_trailers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]},
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
		},
		{
			name: "response meta all in headers allowed for error",
			expected: `{
				"error": {"code": 5},
				"response_headers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]}
				],
				"response_trailers": [
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
			actual: `{
				"error": {"code": 5},
				"response_headers": [
					{"name": "abc", "value": ["xyz", "123"]},
					{"name": "xyz", "value": ["value1"]},
					{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
				]
			}`,
		},
		{
			name: "error code mismatch",
			expected: `{
				"error": {
					"code": 5,
					"message": "foobar"
				}
			}`,
			actual: `{
				"error": {
					"code": 11,
					"message": "foobar"
				}
			}`,
			expectedErrors: []string{
				`actual error {code: 11 (out_of_range), message: "foobar"} does not match expected code 5 (not_found)`,
			},
		},
		{
			name: "error message mismatch",
			expected: `{
				"error": {
					"code": 5,
					"message": "foobar"
				}
			}`,
			actual: `{
				"error": {
					"code": 5,
					"message": "oof!"
				}
			}`,
			expectedErrors: []string{
				`actual error {code: 5 (not_found), message: "oof!"} does not match expected message "foobar"`,
			},
		},
		{
			name: "error detail mismatch",
			expected: `{
				"error": {
					"code": 5,
					"message": "foobar",
					"details": [
						{
							"@type": "/google.protobuf.Int32Value",
							"value": 123
						},
						{
							"@type": "/google.protobuf.StringValue",
							"value": "foobar"
						}
					]
				}
			}`,
			actual: `{
				"error": {
					"code": 5,
					"message": "foobar",
					"details": [
						{
							"@type": "/google.protobuf.Int32Value",
							"value": 456
						},
						{
							"@type": "/google.protobuf.StringValue",
							"value": "bobloblaw"
						}
					]
				}
			}`,
			expectedErrors: []string{
				"actual error detail #1 does not match expected error detail",
				"actual error detail #2 does not match expected error detail",
			},
		},
		{
			name: "missing error",
			expected: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					}
				],
				"error": {
					"code": 5,
					"message": "foobar"
				}
			}`,
			actual: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					}
				]
			}`,
			expectedErrors: []string{
				"expecting an error but received none",
			},
		},
		{
			name: "unexpected error",
			expected: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					}
				],
				"error": {
					"code": 5,
					"message": "foobar"
				}
			}`,
			expectedErrors: []string{
				"received an unexpected error",
			},
		},
		{
			name: "mismatch response count",
			expected: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					},
					{
						"data": "abcdefgh"
					}
				]
			}`,
			expectedErrors: []string{
				"expecting 1 response messages but instead got 2",
			},
		},
		{
			name: "mismatch response data",
			expected: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					},
					{
						"data": "12345678"
					}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "abc", "value": ["xyz", "123"]},
								{"name": "xyz", "value": ["value1"]},
								{"name": "Case-Does-Not-Matter-For-Name", "value": ["value2"]}
							]
						}
					},
					{
						"data": "abcdefgh"
					}
				]
			}`,
			expectedErrors: []string{
				"response #2: expecting data d76df8e7aefc, got 69b71d79f821",
			},
		},
		{
			name: "mismatch request count",
			expected: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 123},
								{"@type": "/google.protobuf.Int32Value", "value": 456},
								{"@type": "/google.protobuf.Int32Value", "value": 789}
							]
						}
					}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 123},
								{"@type": "/google.protobuf.Int32Value", "value": 456}
							]
						}
					}
				]
			}`,
			expectedErrors: []string{
				"expecting 3 request messages to be described but instead got 2",
			},
		},
		{
			name: "mismatch request data",
			expected: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 123},
								{"@type": "/google.protobuf.Int32Value", "value": 456}
							]
						}
					}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 101},
								{"@type": "/google.protobuf.Int32Value", "value": 404}
							]
						}
					}
				]
			}`,
			expectedErrors: []string{
				"request #1: did not survive round-trip",
				"request #2: did not survive round-trip",
			},
		},
		{
			name: "everything is wrong 😱",
			expected: `{
				"response_headers": [
					{"name": "abc", "value": ["xyz","123"]}
				],
				"error": {
					"code": 5,
					"message": "foobar",
					"details": [
						{"@type":"/google.protobuf.Empty", "value":{}}
					]
				},
				"payloads": [
					{
						"data": "abcdefgh",
						"request_info": {
							"request_headers": [
								{"name": "foo", "value": ["bar", "baz"]}
							],
							"timeout_ms": 12345,
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 123}
							]
						}
					},
					{
						"data": "abcdefgh"
					},
					{
						"data": "abcdefgh"
					}
				],
				"response_trailers": [
					{"name": "xyz", "value": ["value1"]}
				]
			}`,
			actual: `{
				"payloads": [
					{
						"data": "1234",
						"request_info": {
							"requests": [
								{"@type": "/google.protobuf.Int32Value", "value": 999},
								{"@type": "/google.protobuf.Int32Value", "value": 123}
							]
						}
					}
				]
			}`,
			// It tries to describe everything wrong, all in one shot.
			expectedErrors: []string{
				`expecting an error but received none`,
				`expecting 3 response messages but instead got 1`,
				`response #1: expecting data 69b71d79f821, got d76df8`,
				`actual request headers missing "foo"`,
				`server did not echo back a timeout but one was expected (12345 ms)`,
				`expecting 1 request messages to be described but instead got 2`,
				`request #1: did not survive round-trip`,
				`actual response headers missing "abc"`,
				`actual response trailers missing "xyz"`,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, &testTrie{}, &testTrie{}, nil)

			expected := &conformancev1.TestCase{
				Request:          &conformancev1.ClientCompatRequest{StreamType: conformancev1.StreamType_STREAM_TYPE_UNARY},
				ExpectedResponse: &conformancev1.ClientResponseResult{},
			}
			err := protojson.Unmarshal(([]byte)(testCase.expected), expected.ExpectedResponse)
			require.NoError(t, err)

			actual := &conformancev1.ClientResponseResult{}
			actualJSON := testCase.actual
			if actualJSON == "" {
				actualJSON = testCase.expected
			}
			err = protojson.Unmarshal(([]byte)(actualJSON), actual)
			require.NoError(t, err)

			results.assert(testCase.name, expected, actual)
			err = results.outcomes[testCase.name].actualFailure
			if len(testCase.expectedErrors) == 0 {
				require.NoError(t, err)
			} else {
				var errs multiErrors
				if !errors.As(err, &errs) {
					errs = multiErrors{err}
				}
				assert.Len(t, errs, len(testCase.expectedErrors))
				for i := 0; i < len(errs) && i < len(testCase.expectedErrors); i++ {
					assert.ErrorContains(t, errs[i], testCase.expectedErrors[i])
				}
			}
		})
	}
}

func TestResults_Assert_TimeoutCanceled(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name          string
		mode          conformancev1.TestSuite_TestMode
		httpVersion   conformancev1.HTTPVersion
		noTimeout     bool
		otherAllowed  []conformancev1.Code
		expectFailure bool
	}{
		{
			name:        "server mode",
			mode:        conformancev1.TestSuite_TEST_MODE_SERVER,
			httpVersion: conformancev1.HTTPVersion_HTTP_VERSION_2,
		},
		{
			name:        "server mode http3",
			mode:        conformancev1.TestSuite_TEST_MODE_SERVER,
			httpVersion: conformancev1.HTTPVersion_HTTP_VERSION_3,
		},
		{
			name:        "unspecified mode",
			mode:        conformancev1.TestSuite_TEST_MODE_UNSPECIFIED,
			httpVersion: conformancev1.HTTPVersion_HTTP_VERSION_2,
		},
		{
			name:          "client mode",
			mode:          conformancev1.TestSuite_TEST_MODE_CLIENT,
			httpVersion:   conformancev1.HTTPVersion_HTTP_VERSION_2,
			expectFailure: true,
		},
		{
			name:          "server mode http1",
			mode:          conformancev1.TestSuite_TEST_MODE_SERVER,
			httpVersion:   conformancev1.HTTPVersion_HTTP_VERSION_1,
			expectFailure: true,
		},
		{
			name:          "server mode no timeout",
			mode:          conformancev1.TestSuite_TEST_MODE_SERVER,
			httpVersion:   conformancev1.HTTPVersion_HTTP_VERSION_2,
			noTimeout:     true,
			expectFailure: true,
		},
		{
			name:          "server mode other allowed codes",
			mode:          conformancev1.TestSuite_TEST_MODE_SERVER,
			httpVersion:   conformancev1.HTTPVersion_HTTP_VERSION_2,
			otherAllowed:  []conformancev1.Code{conformancev1.Code_CODE_INTERNAL},
			expectFailure: true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			results := newResults(testCase.mode, 0, &testTrie{}, &testTrie{}, nil)
			request := &conformancev1.ClientCompatRequest{
				StreamType:  conformancev1.StreamType_STREAM_TYPE_UNARY,
				HttpVersion: testCase.httpVersion,
			}
			if !testCase.noTimeout {
				request.TimeoutMs = new(uint32(200))
			}
			definition := &conformancev1.TestCase{
				Request: request,
				ExpectedResponse: &conformancev1.ClientResponseResult{
					Error: &conformancev1.Error{Code: conformancev1.Code_CODE_DEADLINE_EXCEEDED},
				},
				OtherAllowedErrorCodes: testCase.otherAllowed,
			}
			actual := &conformancev1.ClientResponseResult{
				Error: &conformancev1.Error{Code: conformancev1.Code_CODE_CANCELED},
			}

			results.assert(testCase.name, definition, actual)
			err := results.outcomes[testCase.name].actualFailure
			if testCase.expectFailure {
				require.ErrorContains(t, err, "does not match expected code 4 (deadline_exceeded)")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestResults_ServerSideband(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("foo/bar/1", false, nil)
	results.setOutcome("foo/bar/2", false, errors.New("fail"))
	results.setOutcome("foo/bar/3", false, nil)
	results.setOutcome("known-to-fail/1", false, nil)
	results.setOutcome("known-to-fail/2", false, errors.New("fail"))
	results.recordSideband("foo/bar/2", "something awkward in wire format")
	results.recordSideband("foo/bar/3", "something awkward in wire format")
	results.recordSideband("known-to-fail/1", "something awkward in wire format")

	logger := &internal.SimplePrinter{}
	success := results.report(logger)
	require.False(t, success)
	lines := errorMessages(logger.Messages)
	require.Len(t, lines, 4)
	require.Equal(t, []string{
		"FAILED: foo/bar/2:\n\tsomething awkward in wire format; fail\n",
		"FAILED: foo/bar/3:\n\tsomething awkward in wire format\n",
		"INFO: known-to-fail/1 failed (as expected):\n\tsomething awkward in wire format\n",
		"INFO: known-to-fail/2 failed (as expected):\n\tfail\n",
	}, lines)
}

func TestResults_Report(t *testing.T) {
	t.Parallel()
	results := newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	logger := &internal.SimplePrinter{}

	// No test cases? Report success.
	success := results.report(logger)
	require.True(t, success)

	// Only successful outcomes? Report success.
	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("foo/bar/1", false, nil)
	success = results.report(logger)
	require.True(t, success)

	// Unexpected failure? Report failure.
	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("foo/bar/1", false, errors.New("ruh roh"))
	success = results.report(logger)
	require.False(t, success)

	// Unexpected failure during setup? Report failure.
	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("foo/bar/1", true, errors.New("ruh roh"))
	success = results.report(logger)
	require.False(t, success)

	// Expected failure? Report success.
	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("known-to-fail/1", false, errors.New("ruh roh"))
	success = results.report(logger)
	require.True(t, success)

	// Setup error from expected failure? Report failure (setup errors never acceptable).
	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("known-to-fail/1", true, errors.New("ruh roh"))
	success = results.report(logger)
	require.False(t, success)

	// Flaky? Report success whether it passes or fails
	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("known-to-flake/1", false, nil) // succeeds
	success = results.report(logger)
	require.True(t, success)

	results = newResults(conformancev1.TestSuite_TEST_MODE_UNSPECIFIED, 0, makeKnownFailing(), makeKnownFlaky(), nil)
	results.setOutcome("known-to-flake/1", false, errors.New("ruh roh"))
	success = results.report(logger)
	require.True(t, success)
}

func TestCanonicalizeHeaderVals(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name   string
		input  []string
		output []string
	}{
		{
			name:   "single-combined-value",
			input:  []string{"a, b, c, d"},
			output: []string{"a", "b", "c", "d"},
		},
		{
			name:   "single-combined-value-no-spaces",
			input:  []string{"a,b,c,d"},
			output: []string{"a", "b", "c", "d"},
		},
		{
			name:   "single-combined-value-more-spaces",
			input:  []string{"a , b , c , d"},
			output: []string{"a", "b", "c", "d"},
		},
		{
			name:   "multiple-values",
			input:  []string{"a", "b", "c", "d"},
			output: []string{"a", "b", "c", "d"},
		},
		{
			name: "mix-of-single-and-combined-values",
			input: []string{
				"a, b, c",
				"d, e",
				"f"},
			output: []string{"a", "b", "c", "d", "e", "f"},
		},
		{
			name:   "preserves-leading-and-trailing-whitespace",
			input:  []string{"   a, b, c, d   "},
			output: []string{"   a", "b", "c", "d   "},
		},
		{
			name:   "preserves-extra-interior-whitespace",
			input:  []string{"   a,   b ,  c  ,  d   "},
			output: []string{"   a", "  b", " c ", " d   "},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			result := canonicalizeHeaderVals(testCase.input)
			require.Equal(t, testCase.output, result)
		})
	}
}

func TestExpectedCodeString(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		expectedCode   conformancev1.Code
		otherCodes     []conformancev1.Code
		expectedString string
	}{
		{
			expectedCode:   conformancev1.Code_CODE_ABORTED,
			expectedString: "10 (aborted)",
		},
		{
			expectedCode:   conformancev1.Code_CODE_ABORTED,
			otherCodes:     []conformancev1.Code{conformancev1.Code_CODE_INTERNAL},
			expectedString: "10 (aborted) or 13 (internal)",
		},
		{
			expectedCode:   conformancev1.Code_CODE_ABORTED,
			otherCodes:     []conformancev1.Code{conformancev1.Code_CODE_INTERNAL, conformancev1.Code_CODE_CANCELED},
			expectedString: "10 (aborted), 13 (internal), or 1 (canceled)",
		},
		{
			expectedCode: conformancev1.Code_CODE_ABORTED,
			otherCodes: []conformancev1.Code{
				conformancev1.Code_CODE_INTERNAL, conformancev1.Code_CODE_CANCELED, conformancev1.Code_CODE_ALREADY_EXISTS,
			},
			expectedString: "10 (aborted), 13 (internal), 1 (canceled), or 6 (already_exists)",
		},
	}
	for _, testCase := range testCases {
		t.Run(fmt.Sprintf("%d_other_codes", len(testCase.otherCodes)), func(t *testing.T) {
			t.Parallel()
			require.Equal(t, testCase.expectedString, expectedCodeString(testCase.expectedCode, testCase.otherCodes))
		})
	}
}

func TestExpectedMessageString(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		expectedMessage string
		otherMessages   []string
		expectedString  string
	}{
		{
			expectedMessage: "100%",
			expectedString:  `"100%"`,
		},
		{
			expectedMessage: "%zz",
			otherMessages:   []string{"?zz"},
			expectedString:  `"%zz" or "?zz"`,
		},
		{
			expectedMessage: "%zz",
			otherMessages:   []string{"?zz", "\uFFFDzz"},
			expectedString:  "\"%zz\", \"?zz\", or \"\uFFFDzz\"",
		},
	}
	for _, testCase := range testCases {
		t.Run(fmt.Sprintf("%d_other_messages", len(testCase.otherMessages)), func(t *testing.T) {
			t.Parallel()
			require.Equal(t, testCase.expectedString, expectedMessageString(testCase.expectedMessage, testCase.otherMessages))
		})
	}
}

func TestResults_Assert_OtherAllowedErrorMessages(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name            string
		expectedMessage *string
		otherMessages   []string
		otherCodes      []conformancev1.Code
		actualCode      conformancev1.Code // defaults to CODE_UNAUTHENTICATED
		actualMessage   string
		expectedError   string
	}{
		{
			name:            "matches-expected-message",
			expectedMessage: new("%zz"),
			otherMessages:   []string{"?zz", "\uFFFDzz"},
			actualMessage:   "%zz",
		},
		{
			name:            "matches-other-message",
			expectedMessage: new("%zz"),
			otherMessages:   []string{"?zz", "\uFFFDzz"},
			actualMessage:   "\uFFFDzz",
		},
		{
			name:            "matches-no-message",
			expectedMessage: new("%zz"),
			otherMessages:   []string{"?zz", "\uFFFDzz"},
			actualMessage:   "zz",
			expectedError: `actual error {code: 16 (unauthenticated), message: "zz"} ` +
				"does not match expected message \"%zz\", \"?zz\", or \"\uFFFDzz\"",
		},
		{
			name:            "no-other-messages",
			expectedMessage: new("100%"),
			actualMessage:   "100%25",
			expectedError: `actual error {code: 16 (unauthenticated), message: "100%25"} ` +
				`does not match expected message "100%"`,
		},
		{
			name:          "no-expected-message",
			actualMessage: "anything",
		},
		{
			name:          "other-messages-without-expected-message",
			otherMessages: []string{"?zz"},
			actualMessage: "anything",
		},
		{
			name:            "code-mismatch-with-other-message",
			expectedMessage: new("%zz"),
			otherMessages:   []string{"?zz"},
			actualCode:      conformancev1.Code_CODE_INTERNAL,
			actualMessage:   "?zz",
			expectedError: `actual error {code: 13 (internal), message: "?zz"} ` +
				`does not match expected code 16 (unauthenticated)`,
		},
		{
			name:            "other-code-with-other-message",
			expectedMessage: new("%zz"),
			otherMessages:   []string{"?zz"},
			otherCodes:      []conformancev1.Code{conformancev1.Code_CODE_INTERNAL},
			actualCode:      conformancev1.Code_CODE_INTERNAL,
			actualMessage:   "?zz",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			actualCode := testCase.actualCode
			if actualCode == conformancev1.Code_CODE_UNSPECIFIED {
				actualCode = conformancev1.Code_CODE_UNAUTHENTICATED
			}
			results := newResults(conformancev1.TestSuite_TEST_MODE_CLIENT, 0, &testTrie{}, &testTrie{}, nil)
			definition := &conformancev1.TestCase{
				Request: &conformancev1.ClientCompatRequest{StreamType: conformancev1.StreamType_STREAM_TYPE_UNARY},
				ExpectedResponse: &conformancev1.ClientResponseResult{
					Error: &conformancev1.Error{
						Code:    conformancev1.Code_CODE_UNAUTHENTICATED,
						Message: testCase.expectedMessage,
					},
				},
				OtherAllowedErrorCodes:    testCase.otherCodes,
				OtherAllowedErrorMessages: testCase.otherMessages,
			}
			actual := &conformancev1.ClientResponseResult{
				Error: &conformancev1.Error{
					Code:    actualCode,
					Message: new(testCase.actualMessage),
				},
			}
			results.assert(testCase.name, definition, actual)
			err := results.outcomes[testCase.name].actualFailure
			if testCase.expectedError == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, testCase.expectedError)
			}
		})
	}
}

func TestResults_Assert_WebSocketConnectKeys(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name          string
		mode          conformancev1.TestSuite_TestMode
		webSocket     bool
		expectedError string
	}{
		{
			name:      "websocket-server",
			mode:      conformancev1.TestSuite_TEST_MODE_SERVER,
			webSocket: true,
			expectedError: `actual response headers include reserved key "connect-custom"` + "\n" +
				`actual response trailers include reserved key "connect-other"`,
		},
		{
			name:      "websocket-client",
			mode:      conformancev1.TestSuite_TEST_MODE_CLIENT,
			webSocket: true,
		},
		{
			name: "connect-server",
			mode: conformancev1.TestSuite_TEST_MODE_SERVER,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			results := newResults(testCase.mode, 0, &testTrie{}, &testTrie{}, nil)
			definition := &conformancev1.TestCase{
				Request:          &conformancev1.ClientCompatRequest{UseWebsocket: testCase.webSocket},
				ExpectedResponse: &conformancev1.ClientResponseResult{},
			}
			actual := &conformancev1.ClientResponseResult{
				ResponseHeaders: []*conformancev1.Header{
					{Name: "x-ok", Value: []string{"1"}},
					{Name: "Connect-Custom", Value: []string{"1"}},
				},
				ResponseTrailers: []*conformancev1.Header{
					{Name: "connect-other", Value: []string{"1"}},
				},
			}
			results.assert(testCase.name, definition, actual)
			err := results.outcomes[testCase.name].actualFailure
			if testCase.expectedError == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, testCase.expectedError)
			}
		})
	}
}

func makeKnownFailing() *testTrie {
	return parsePatterns([]string{"known-to-fail/**"})
}

func makeKnownFlaky() *testTrie {
	return parsePatterns([]string{"known-to-flake/**"})
}

func errorMessages(msgs []string) []string {
	var errs []string
	for _, msg := range msgs {
		if strings.HasPrefix(msg, "FAILED: ") || strings.HasPrefix(msg, "INFO: ") {
			errs = append(errs, msg)
		}
	}
	return errs
}
