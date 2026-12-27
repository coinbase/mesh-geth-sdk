// Copyright 2022 Coinbase, Inc.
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
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/eth/tracers/logger"
)

// convert raw eth data from SDKClient to rosetta

const (
	tracerPath = "client/call_tracer.js"
)

var (
	tracerTimeout = "120s"
	nativeTracer  = "callTracer"
)

// RethCompatibleTraceConfig copies the fields from github.com/ethereum/go-ethereum/eth/tracers.TraceConfig
// but defines json-encoding tags that use the correct casing. We've seen that geth is case-insensitive,
// but reth implementations are case-sensitive (because they use the rust standard library `serde`).
//
// Using the builtin geth trace config struct when calling reth nodes causes the default tracer
// to be used instead of callTracer, which causes the node to return huge (1.5Gb) payloads that consume
// lots of resources on the node and client.
type RethCompatibleTraceConfig struct {
	*logger.Config

	Tracer  *string `json:"tracer"`
	Timeout *string `json:"timeout"`
	Reexec  *uint64 `json:"reexec"`

	// Config specific to given tracer. Note struct logger
	// config are historically embedded in main object.
	TracerConfig json.RawMessage `json:"tracerConfig"`
}

func GetTraceConfig(useNative bool) (*RethCompatibleTraceConfig, error) {
	if useNative {
		return &RethCompatibleTraceConfig{
			Timeout: &tracerTimeout,
			Tracer:  &nativeTracer,
		}, nil
	}
	return loadTraceConfig()
}

func loadTraceConfig() (*RethCompatibleTraceConfig, error) {
	loadedFile, err := os.ReadFile(tracerPath)
	if err != nil {
		return nil, fmt.Errorf("could not load tracer file: %w", err)
	}

	loadedTracer := string(loadedFile)
	return &RethCompatibleTraceConfig{
		Timeout: &tracerTimeout,
		Tracer:  &loadedTracer,
	}, nil
}

// geth traces types
type rpcCall struct {
	Result *Call `json:"result"`
}

// EVMTransfer is an Ethereum debug trace.
type EVMTransfer struct {
	Purpose string          `json:"purpose"`
	From    *common.Address `json:"from"`
	To      *common.Address `json:"to"`
	Value   *big.Int        `json:"value"`
}

// UnmarshalJSON is a custom unmarshaler for Call.
func (t *EVMTransfer) UnmarshalJSON(input []byte) error {
	type CustomTrace struct {
		Purpose string          `json:"purpose"`
		From    *common.Address `json:"from"`
		To      *common.Address `json:"to"`
		Value   *hexutil.Big    `json:"value"`
	}
	var dec CustomTrace
	if err := json.Unmarshal(input, &dec); err != nil {
		return err
	}

	t.Purpose = dec.Purpose
	t.From = dec.From
	t.To = dec.To
	if dec.From != nil {
		t.From = dec.From
	} else {
		t.From = nil
	}
	if dec.To != nil {
		t.To = dec.To
	} else {
		t.To = nil
	}
	if dec.Value != nil {
		t.Value = (*big.Int)(dec.Value)
	} else {
		t.Value = new(big.Int)
	}
	return nil
}

// Call is an Ethereum debug trace.
type Call struct {
	BeforeEVMTransfers []*EVMTransfer `json:"beforeEVMTransfers"`
	AfterEVMTransfers  []*EVMTransfer `json:"afterEVMTransfers"`
	Type               string         `json:"type"`
	From               common.Address `json:"from"`
	To                 common.Address `json:"to"`
	Value              *big.Int       `json:"value"`
	GasUsed            *big.Int       `json:"gasUsed"`
	Revert             bool
	ErrorMessage       string  `json:"error"`
	Calls              []*Call `json:"calls"`
}

type FlatCall struct {
	BeforeEVMTransfers []*EVMTransfer `json:"beforeEVMTransfers"`
	AfterEVMTransfers  []*EVMTransfer `json:"afterEVMTransfers"`
	Type               string         `json:"type"`
	From               common.Address `json:"from"`
	To                 common.Address `json:"to"`
	Value              *big.Int       `json:"value"`
	GasUsed            *big.Int       `json:"gasUsed"`
	Revert             bool
	ErrorMessage       string `json:"error"`
}

func (t *Call) flatten() *FlatCall {
	return &FlatCall{
		BeforeEVMTransfers: t.BeforeEVMTransfers,
		AfterEVMTransfers:  t.AfterEVMTransfers,
		Type:               t.Type,
		From:               t.From,
		To:                 t.To,
		Value:              t.Value,
		GasUsed:            t.GasUsed,
		Revert:             t.Revert,
		ErrorMessage:       t.ErrorMessage,
	}
}

// UnmarshalJSON is a custom unmarshaler for Call.
func (t *Call) UnmarshalJSON(input []byte) error {
	type CustomTrace struct {
		BeforeEVMTransfers []*EVMTransfer `json:"beforeEVMTransfers"`
		AfterEVMTransfers  []*EVMTransfer `json:"afterEVMTransfers"`
		Type               string         `json:"type"`
		From               string         `json:"from"` // string here to avoid erroring when "from" is a blank string
		To                 common.Address `json:"to"`
		Value              *hexutil.Big   `json:"value"`
		GasUsed            *hexutil.Big   `json:"gasUsed"`
		Revert             bool
		ErrorMessage       string  `json:"error"`
		Calls              []*Call `json:"calls"`
	}
	var dec CustomTrace
	if err := json.Unmarshal(input, &dec); err != nil {
		return err
	}

	t.BeforeEVMTransfers = dec.BeforeEVMTransfers
	t.AfterEVMTransfers = dec.AfterEVMTransfers
	t.Type = dec.Type
	t.From = common.HexToAddress(dec.From)
	t.To = dec.To
	if dec.Value != nil {
		t.Value = (*big.Int)(dec.Value)
	} else {
		t.Value = new(big.Int)
	}
	if dec.GasUsed != nil {
		t.GasUsed = (*big.Int)(dec.GasUsed)
	} else {
		t.GasUsed = new(big.Int)
	}
	if dec.ErrorMessage != "" {
		// Any error surfaced by the decoder means that the Transaction
		// has reverted.
		t.Revert = true
	}
	t.ErrorMessage = dec.ErrorMessage
	t.Calls = dec.Calls
	return nil
}

// Open Ethereum API traces
type OpenEthTraceCall struct {
	Output string         `json:"output"`
	Trace  []OpenEthTrace `json:"trace"`
}

type OpenEthTrace struct {
	Subtraces       int64         `json:"subtraces"`
	Action          OpenEthAction `json:"action"`
	Type            string        `json:"type"`
	TransactionHash string        `json:"transactionHash"`
	// TraceAddress is the position of the trace in the call tree: the root
	// trace has an empty address and each child appends its index.
	TraceAddress []int `json:"traceAddress"`
	// Error is set when the call failed. State changes made by a failed call,
	// and by all of its subtraces, are rolled back.
	Error  string `json:"error"`
	Result *struct {
		Address common.Address `json:"address"`
	} `json:"result"`
}

type OpenEthAction struct {
	Type    string         `json:"callType"`
	From    common.Address `json:"from"`
	To      common.Address `json:"to"`
	Value   *big.Int       `json:"value"`
	GasUsed *big.Int       `json:"gas"`
}

func (t *Call) init() []*FlatCall { // nolint
	if t.Value == nil {
		t.Value = new(big.Int)
	}
	if t.GasUsed == nil {
		t.GasUsed = new(big.Int)
	}
	// if len(t.Error) > 0 {
	//	// Any error surfaced by the decoder means that the transaction
	//	// has reverted.
	//	t.Revert = true
	//}

	results := []*FlatCall{t.flatten()}
	for _, child := range t.Calls {
		// Ensure all children of a reverted call
		// are also reverted!
		if t.Revert {
			child.Revert = true

			// Copy error message from parent
			// if child does not have one
			// if len(child.Error) == 0 {
			//	child.Error = t.Error
			//}
		}

		children := child.init()
		results = append(results, children...)
	}

	return results
}

// UnmarshalJSON is a custom unmarshaler for OpenEthAction.
func (t *OpenEthAction) UnmarshalJSON(input []byte) error {
	type CustomTrace struct {
		Type          string          `json:"callType"`
		From          common.Address  `json:"from"`
		To            common.Address  `json:"to"`
		Value         *hexutil.Big    `json:"value"`
		GasUsed       *hexutil.Big    `json:"gas"`
		Address       *common.Address `json:"address"`
		RefundAddress common.Address  `json:"refundAddress"`
		Balance       *hexutil.Big    `json:"balance"`
	}
	var dec CustomTrace
	if err := json.Unmarshal(input, &dec); err != nil {
		return err
	}

	t.Type = dec.Type
	t.From = dec.From
	t.To = dec.To
	if dec.Value != nil {
		t.Value = dec.Value.ToInt()
	} else {
		t.Value = new(big.Int)
	}
	if dec.GasUsed != nil {
		t.GasUsed = dec.GasUsed.ToInt()
	} else {
		t.GasUsed = new(big.Int)
	}
	if dec.Address != nil && dec.Balance != nil {
		t.From = *dec.Address
		t.To = dec.RefundAddress
		t.Value = dec.Balance.ToInt()
	}
	return nil
}

// FlattenOpenEthTraces flattens the traces of a single transaction.
//
// A trace is marked as reverted when it reports an error or when any of its
// ancestors (as identified by the trace address) reported one, because the
// EVM rolls back a failed call together with everything it called.
func FlattenOpenEthTraces(data *OpenEthTraceCall, flattened []*FlatCall) []*FlatCall {
	// reverted maps the trace address of each failed trace to its error.
	reverted := make(map[string]string)
	for _, child := range data.Trace {
		if child.Error != "" && child.TraceAddress != nil {
			reverted[openEthTraceAddressKey(child.TraceAddress)] = child.Error
		}
	}
	for _, child := range data.Trace {
		revert, errorMessage := openEthTraceRevert(child, reverted)

		action := child.Action
		traceType := action.Type
		if traceType == "" {
			traceType = child.Type
		}
		switch child.Type {
		case "suicide", "selfdestruct":
			traceType = "SELFDESTRUCT"
		case "create", "create2":
			if child.Result != nil {
				action.To = child.Result.Address
			}
		}
		flattenCall := &FlatCall{
			Type:         traceType,
			From:         action.From,
			To:           action.To,
			Value:        action.Value,
			GasUsed:      action.GasUsed,
			Revert:       revert,
			ErrorMessage: errorMessage,
		}
		flattened = append(flattened, flattenCall)
	}
	return flattened
}

// openEthTraceRevert reports whether a trace was rolled back, either because
// it failed itself or because one of its ancestors did, along with the error
// to surface. A trace without an error inherits the error of its closest
// failed ancestor.
func openEthTraceRevert(trace OpenEthTrace, reverted map[string]string) (bool, string) {
	if trace.Error != "" {
		return true, trace.Error
	}
	for depth := len(trace.TraceAddress) - 1; depth >= 0; depth-- {
		if errorMessage, ok := reverted[openEthTraceAddressKey(trace.TraceAddress[:depth])]; ok {
			return true, errorMessage
		}
	}
	return false, ""
}

// openEthTraceAddressKey returns a map key for a trace address.
func openEthTraceAddressKey(traceAddress []int) string {
	parts := make([]string, len(traceAddress))
	for i, index := range traceAddress {
		parts[i] = strconv.Itoa(index)
	}
	return strings.Join(parts, ",")
}
