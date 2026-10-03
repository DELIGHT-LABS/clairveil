package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/DELIGHT-LABS/clairveil/internal/privatefile"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client"
)

const (
	privacyLatencyTraceFileEnv   = "CLAIRVEIL_PRIVACY_LATENCY_TRACE_FILE"
	privacyLatencyFlowIDEnv      = "CLAIRVEIL_PRIVACY_LATENCY_FLOW_ID"
	privacyLatencyFlowProfileEnv = "CLAIRVEIL_PRIVACY_LATENCY_FLOW_PROFILE"
	privacyLatencyModeEnv        = "CLAIRVEIL_PRIVACY_LATENCY_MODE"
	privacyLatencyColdWarmEnv    = "CLAIRVEIL_PRIVACY_LATENCY_COLD_WARM"
)

type privacyLatencyFlow struct {
	mu              sync.Mutex
	traceFile       string
	flowID          string
	flowProfile     string
	latencyMode     string
	coldWarm        string
	startedAt       time.Time
	prepareRecorded bool
	finished        bool
	appendErr       error
	submitted       bool
}

type privacyLatencyTraceEvent struct {
	SchemaVersion string  `json:"schema_version"`
	FlowID        string  `json:"flow_id"`
	FlowProfile   string  `json:"flow_profile"`
	LatencyMode   string  `json:"latency_mode"`
	ColdWarm      string  `json:"cold_warm"`
	Phase         string  `json:"phase"`
	StartedAt     string  `json:"started_at"`
	EndedAt       string  `json:"ended_at"`
	DurationMS    float64 `json:"duration_ms"`
	Success       bool    `json:"success"`
	Error         string  `json:"error,omitempty"`
	TxHash        string  `json:"txhash,omitempty"`
}

func newPrivacyLatencyFlow(defaultFlowProfile string) (*privacyLatencyFlow, error) {
	traceFile := strings.TrimSpace(os.Getenv(privacyLatencyTraceFileEnv))
	if traceFile == "" {
		return nil, nil
	}
	if err := privatefile.Append(traceFile, nil); err != nil {
		return nil, fmt.Errorf("privacy latency trace preflight: %w", err)
	}

	flowProfile := strings.TrimSpace(os.Getenv(privacyLatencyFlowProfileEnv))
	if flowProfile == "" {
		flowProfile = strings.TrimSpace(defaultFlowProfile)
	}
	latencyMode := strings.TrimSpace(os.Getenv(privacyLatencyModeEnv))
	if latencyMode == "" {
		latencyMode = "native"
	}
	coldWarm := strings.TrimSpace(os.Getenv(privacyLatencyColdWarmEnv))
	if coldWarm == "" {
		coldWarm = "warm"
	}

	return &privacyLatencyFlow{
		traceFile:   traceFile,
		flowID:      latencyFlowID(),
		flowProfile: flowProfile,
		latencyMode: latencyMode,
		coldWarm:    coldWarm,
		startedAt:   time.Now(),
	}, nil
}

func latencyFlowID() string {
	if value := strings.TrimSpace(os.Getenv(privacyLatencyFlowIDEnv)); value != "" {
		return value
	}

	var bz [16]byte
	if _, err := rand.Read(bz[:]); err == nil {
		return hex.EncodeToString(bz[:])
	}
	return time.Now().UTC().Format("20060102T150405.000000000")
}

func (f *privacyLatencyFlow) recordPrepareUntil(endedAt time.Time) {
	if f == nil {
		return
	}

	f.mu.Lock()
	if f.prepareRecorded {
		f.mu.Unlock()
		return
	}
	f.prepareRecorded = true
	startedAt := f.startedAt
	f.mu.Unlock()

	f.recordPhaseWindow("prepare", startedAt, endedAt, nil, "")
}

func (f *privacyLatencyFlow) recordPhase(phase string, startedAt time.Time, err error) {
	if f == nil {
		return
	}
	f.recordPhaseWindow(phase, startedAt, time.Now(), err, "")
}

func (f *privacyLatencyFlow) recordSubmit(startedAt time.Time, txHash string, err error) {
	if f == nil {
		return
	}
	f.recordPhaseWindow("submit", startedAt, time.Now(), err, txHash)
}

// markSubmitted is called only after a successful broadcast response, never
// from the nil error returned for generation, simulation, or user cancellation.
func (f *privacyLatencyFlow) markSubmitted() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.submitted = true
	f.mu.Unlock()
}

func (f *privacyLatencyFlow) withBroadcastClient(ctx client.Context) client.Context {
	if f == nil || ctx.Client == nil {
		return ctx
	}
	return ctx.WithClient(latencyBroadcastClient{CometRPC: ctx.Client, flow: f})
}

// Observe the SDK's actual RPC result without changing its confirmation,
// signing, generation, or output behavior.
type latencyBroadcastClient struct {
	client.CometRPC
	flow *privacyLatencyFlow
}

func (c latencyBroadcastClient) BroadcastTxSync(ctx context.Context, tx cmttypes.Tx) (*coretypes.ResultBroadcastTx, error) {
	response, err := c.CometRPC.BroadcastTxSync(ctx, tx)
	if err == nil && response != nil && response.Code == 0 {
		c.flow.markSubmitted()
	}
	return response, err
}

func (c latencyBroadcastClient) BroadcastTxAsync(ctx context.Context, tx cmttypes.Tx) (*coretypes.ResultBroadcastTx, error) {
	response, err := c.CometRPC.BroadcastTxAsync(ctx, tx)
	if err == nil && response != nil && response.Code == 0 {
		c.flow.markSubmitted()
	}
	return response, err
}

// finish returns the first append failure, including a failure of the total record.
func (f *privacyLatencyFlow) finish(err error) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	if f.finished {
		first := f.appendErr
		f.mu.Unlock()
		return first
	}
	f.finished = true
	startedAt := f.startedAt
	f.mu.Unlock()
	f.recordPhaseWindow("total", startedAt, time.Now(), err, "")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.appendErr
}

// finishCommand preserves submitted transaction results: trace failure must not
// turn a successful submission into an error that might prompt a retry.
func (f *privacyLatencyFlow) finishCommand(stderr io.Writer, result *error) {
	traceErr := f.finish(*result)
	if traceErr == nil {
		return
	}
	traceErr = fmt.Errorf("privacy latency trace failed: %w", traceErr)
	f.mu.Lock()
	submitted := f.submitted
	f.mu.Unlock()
	if submitted {
		fmt.Fprintln(stderr, traceErr)
		return
	}
	*result = errors.Join(*result, traceErr)
}

func (f *privacyLatencyFlow) recordPhaseWindow(phase string, startedAt time.Time, endedAt time.Time, err error, txHash string) {
	if f == nil || strings.TrimSpace(phase) == "" {
		return
	}
	if endedAt.Before(startedAt) {
		endedAt = startedAt
	}

	event := privacyLatencyTraceEvent{
		SchemaVersion: "clairveil.privacy_latency_trace.v1",
		FlowID:        f.flowID,
		FlowProfile:   f.flowProfile,
		LatencyMode:   f.latencyMode,
		ColdWarm:      f.coldWarm,
		Phase:         phase,
		StartedAt:     startedAt.UTC().Format(time.RFC3339Nano),
		EndedAt:       endedAt.UTC().Format(time.RFC3339Nano),
		DurationMS:    float64(endedAt.Sub(startedAt)) / float64(time.Millisecond),
		Success:       err == nil,
		TxHash:        strings.TrimSpace(txHash),
	}
	if err != nil {
		event.Error = err.Error()
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.appendErr == nil {
		f.appendErr = appendPrivacyLatencyTraceEvent(f.traceFile, event)
	}
}

func appendPrivacyLatencyTraceEvent(path string, event privacyLatencyTraceEvent) error {
	record, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return privatefile.Append(path, append(record, '\n'))
}

func observePrivacyLatencyPhase[T any](flow *privacyLatencyFlow, phase string, fn func() (T, error)) (T, error) {
	startedAt := time.Now()
	result, err := fn()
	if flow != nil {
		flow.recordPhase(phase, startedAt, err)
	}
	return result, err
}
