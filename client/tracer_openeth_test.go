// Copyright 2026 Coinbase, Inc.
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

package client

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/coinbase/rosetta-geth-sdk/configuration"
	mocks "github.com/coinbase/rosetta-geth-sdk/mocks/client"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/semaphore"
)

const (
	openEthRevertedTxHash = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	openEthPartialTxHash  = "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	// openEthRevertedTrace is a transaction whose root call failed. The value
	// transfers made by its subtraces completed on their own but were rolled
	// back with the root call.
	openEthRevertedTrace = `{
		"output": "0x",
		"trace": [
			{
				"action": {"callType": "call", "from": "0x1000000000000000000000000000000000000001", "gas": "0x5208", "to": "0x2000000000000000000000000000000000000002", "value": "0x64"},
				"error": "Reverted",
				"subtraces": 2,
				"traceAddress": [],
				"transactionHash": "` + openEthRevertedTxHash + `",
				"type": "call"
			},
			{
				"action": {"callType": "call", "from": "0x2000000000000000000000000000000000000002", "gas": "0x5208", "to": "0x3000000000000000000000000000000000000003", "value": "0x64"},
				"result": {"gasUsed": "0x0", "output": "0x"},
				"subtraces": 1,
				"traceAddress": [0],
				"transactionHash": "` + openEthRevertedTxHash + `",
				"type": "call"
			},
			{
				"action": {"callType": "call", "from": "0x3000000000000000000000000000000000000003", "gas": "0x5208", "to": "0x4000000000000000000000000000000000000004", "value": "0x1"},
				"result": {"gasUsed": "0x0", "output": "0x"},
				"subtraces": 0,
				"traceAddress": [0, 0],
				"transactionHash": "` + openEthRevertedTxHash + `",
				"type": "call"
			},
			{
				"action": {"callType": "call", "from": "0x2000000000000000000000000000000000000002", "gas": "0x5208", "to": "0x5000000000000000000000000000000000000005", "value": "0x5"},
				"error": "Out of gas",
				"subtraces": 0,
				"traceAddress": [1],
				"transactionHash": "` + openEthRevertedTxHash + `",
				"type": "call"
			}
		]
	}`

	// openEthPartialTrace is a successful transaction in which only one
	// internal call (and the call it made) failed.
	openEthPartialTrace = `{
		"output": "0x",
		"trace": [
			{
				"action": {"callType": "call", "from": "0x1000000000000000000000000000000000000001", "gas": "0x5208", "to": "0x2000000000000000000000000000000000000002", "value": "0xa"},
				"result": {"gasUsed": "0x0", "output": "0x"},
				"subtraces": 2,
				"traceAddress": [],
				"transactionHash": "` + openEthPartialTxHash + `",
				"type": "call"
			},
			{
				"action": {"callType": "call", "from": "0x2000000000000000000000000000000000000002", "gas": "0x5208", "to": "0x3000000000000000000000000000000000000003", "value": "0x3"},
				"error": "Reverted",
				"subtraces": 1,
				"traceAddress": [0],
				"transactionHash": "` + openEthPartialTxHash + `",
				"type": "call"
			},
			{
				"action": {"callType": "call", "from": "0x3000000000000000000000000000000000000003", "gas": "0x5208", "to": "0x4000000000000000000000000000000000000004", "value": "0x2"},
				"result": {"gasUsed": "0x0", "output": "0x"},
				"subtraces": 0,
				"traceAddress": [0, 0],
				"transactionHash": "` + openEthPartialTxHash + `",
				"type": "call"
			},
			{
				"action": {"callType": "call", "from": "0x2000000000000000000000000000000000000002", "gas": "0x5208", "to": "0x5000000000000000000000000000000000000005", "value": "0x4"},
				"result": {"gasUsed": "0x0", "output": "0x"},
				"subtraces": 0,
				"traceAddress": [1],
				"transactionHash": "` + openEthPartialTxHash + `",
				"type": "call"
			}
		]
	}`
)

type openEthFlatCallStatus struct {
	value        string
	revert       bool
	errorMessage string
}

func assertOpenEthFlatCalls(t *testing.T, expected []openEthFlatCallStatus, calls []*FlatCall) {
	t.Helper()

	require.Len(t, calls, len(expected))
	for i, call := range calls {
		assert.Equal(t, expected[i].value, call.Value.String(), "value of trace %d", i)
		assert.Equal(t, expected[i].revert, call.Revert, "revert of trace %d", i)
		assert.Equal(t, expected[i].errorMessage, call.ErrorMessage, "error of trace %d", i)
	}
}

func newOpenEthTraceClient(t *testing.T, method string, arg string, response []byte) (*SDKClient, *mocks.JSONRPC) {
	t.Helper()

	mockJSONRPC := &mocks.JSONRPC{}
	mockJSONRPC.On(
		"CallContext",
		mock.Anything,
		mock.Anything,
		method,
		arg,
		[]string{"trace"},
	).Return(
		nil,
	).Run(
		func(args mock.Arguments) {
			r := args.Get(1).(*json.RawMessage)
			*r = json.RawMessage(response)
		},
	).Once()

	return &SDKClient{
		RPCClient:      &RPCClient{JSONRPC: mockJSONRPC},
		traceSemaphore: semaphore.NewWeighted(100),
		rosettaConfig: configuration.RosettaConfig{
			TraceType: configuration.OpenEthereumTrace,
		},
	}, mockJSONRPC
}

var (
	openEthRevertedExpected = []openEthFlatCallStatus{
		{value: "100", revert: true, errorMessage: "Reverted"},
		{value: "100", revert: true, errorMessage: "Reverted"},
		{value: "1", revert: true, errorMessage: "Reverted"},
		{value: "5", revert: true, errorMessage: "Out of gas"},
	}
	openEthPartialExpected = []openEthFlatCallStatus{
		{value: "10"},
		{value: "3", revert: true, errorMessage: "Reverted"},
		{value: "2", revert: true, errorMessage: "Reverted"},
		{value: "4"},
	}
)

func TestTraceReplayBlockTransactions_Reverts(t *testing.T) {
	blockHash := "0xc08307ec6df58a995dcd2b5f83ddc6a0c08d437b4a97437e35d0f9854321ea35"
	sdkClient, mockJSONRPC := newOpenEthTraceClient(
		t,
		"_replayBlockTransactions",
		blockHash,
		[]byte("["+openEthRevertedTrace+","+openEthPartialTrace+"]"),
	)

	m, err := sdkClient.TraceReplayBlockTransactions(context.Background(), blockHash)
	require.NoError(t, err)
	require.Len(t, m, 2)

	// Every trace of a failed transaction is reverted, including subtraces
	// that did not report an error themselves.
	assertOpenEthFlatCalls(t, openEthRevertedExpected, m[openEthRevertedTxHash])

	// A failed root call in one transaction does not affect the next one, and
	// a failed internal call only reverts its own subtree.
	assertOpenEthFlatCalls(t, openEthPartialExpected, m[openEthPartialTxHash])

	mockJSONRPC.AssertExpectations(t)
}

func TestTraceReplayTransaction_Reverts(t *testing.T) {
	tests := map[string]struct {
		txHash   string
		response []byte
		expected []openEthFlatCallStatus
	}{
		"failed transaction": {
			txHash:   openEthRevertedTxHash,
			response: []byte(openEthRevertedTrace),
			expected: openEthRevertedExpected,
		},
		"failed internal call": {
			txHash:   openEthPartialTxHash,
			response: []byte(openEthPartialTrace),
			expected: openEthPartialExpected,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			sdkClient, mockJSONRPC := newOpenEthTraceClient(t, "_replayTransaction", test.txHash, test.response)

			_, flattened, err := sdkClient.TraceReplayTransaction(context.Background(), test.txHash)
			require.NoError(t, err)
			assertOpenEthFlatCalls(t, test.expected, flattened)

			mockJSONRPC.AssertExpectations(t)
		})
	}
}

func TestTraceReplayTransaction_RevertFixture(t *testing.T) {
	txHash := "0xb358c6958b1cab722752939cbb92e3fec6b6023de360305910ce80c56c3dad9d"
	response, err := os.ReadFile("testdata/trace_tx_revert.json")
	require.NoError(t, err)

	sdkClient, mockJSONRPC := newOpenEthTraceClient(t, "_replayTransaction", txHash, response)

	_, flattened, err := sdkClient.TraceReplayTransaction(context.Background(), txHash)
	require.NoError(t, err)
	assertOpenEthFlatCalls(t, []openEthFlatCallStatus{
		{value: "0", revert: true, errorMessage: "Revert"},
		{value: "0", revert: true, errorMessage: "ExecutionRanOutOfGas"},
	}, flattened)

	mockJSONRPC.AssertExpectations(t)
}

func TestFlattenOpenEthValueActions(t *testing.T) {
	var response OpenEthTraceCall
	err := json.Unmarshal([]byte(`{"trace":[
		{"type":"create","traceAddress":[0],"action":{"value":"0x3"},"result":{"address":"0x1000000000000000000000000000000000000001"}},
		{"type":"suicide","traceAddress":[1],"action":{"address":"0x1000000000000000000000000000000000000001","refundAddress":"0x2000000000000000000000000000000000000002","balance":"0x3"}}
	]}`), &response)
	require.NoError(t, err)
	calls := FlattenOpenEthTraces(&response, nil)
	require.Len(t, calls, 2)
	assert.Equal(t, "create", calls[0].Type)
	assert.Equal(t, "0x1000000000000000000000000000000000000001", calls[0].To.Hex())
	assert.Equal(t, "3", calls[0].Value.String())
	assert.Equal(t, "SELFDESTRUCT", calls[1].Type)
	assert.Equal(t, calls[0].To, calls[1].From)
	assert.Equal(t, "0x2000000000000000000000000000000000000002", calls[1].To.Hex())
	assert.Equal(t, "3", calls[1].Value.String())
}
