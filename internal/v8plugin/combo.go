package v8plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"cpadashboard/internal/parser"
	"cpadashboard/internal/pricing"
	"cpadashboard/internal/store"
)

const visionComboKey = "__vision__"

type targetHealthState struct {
	SuccessCount  int64
	FailureCount  int64
	LastStatus    int
	LastError     string
	CooldownUntil time.Time
}

// ComboHealthTracker tracks per-combo target health, cooldowns, and round-robin rotation.
type ComboHealthTracker struct {
	mu      sync.Mutex
	targets map[string]map[string]*targetHealthState
	rr      map[string]uint64
}

// NewComboHealthTracker initializes a ComboHealthTracker.
func NewComboHealthTracker() *ComboHealthTracker {
	return &ComboHealthTracker{
		targets: make(map[string]map[string]*targetHealthState),
		rr:      make(map[string]uint64),
	}
}

func targetHealthKey(target store.ComboTarget) string {
	model := strings.ToLower(strings.TrimSpace(target.Model))
	provider := strings.ToLower(strings.TrimSpace(target.Provider))
	protocol := strings.ToLower(strings.TrimSpace(target.Protocol))
	if provider == "" && protocol == "" {
		return model
	}
	return strings.Join([]string{model, provider, protocol}, "\x1f")
}

func (t *ComboHealthTracker) getTargetLocked(comboName, model string) *targetHealthState {
	ck := strings.ToLower(strings.TrimSpace(comboName))
	mk := strings.ToLower(strings.TrimSpace(model))
	m, ok := t.targets[ck]
	if !ok {
		m = make(map[string]*targetHealthState)
		t.targets[ck] = m
	}
	st, ok := m[mk]
	if !ok {
		st = &targetHealthState{}
		m[mk] = st
	}
	return st
}

// RecordSuccess increments success count and clears any active cooldown for the target.
func (t *ComboHealthTracker) RecordSuccess(comboName, model string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.getTargetLocked(comboName, model)
	st.SuccessCount++
	st.LastStatus = http.StatusOK
	st.LastError = ""
	st.CooldownUntil = time.Time{}
}

// RecordFailure records a failure and optionally places the target into cooldown.
func (t *ComboHealthTracker) RecordFailure(comboName, model string, status int, errMsg string, cooldownSec int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.getTargetLocked(comboName, model)
	st.FailureCount++
	st.LastStatus = status
	if len(errMsg) > 220 {
		errMsg = errMsg[:220] + "..."
	}
	st.LastError = errMsg
	if cooldownSec > 0 {
		st.CooldownUntil = time.Now().UTC().Add(time.Duration(cooldownSec) * time.Second)
	}
}

// CooldownRemaining returns remaining cooldown duration for a target (0 if healthy).
func (t *ComboHealthTracker) CooldownRemaining(comboName, model string) time.Duration {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	ck := strings.ToLower(strings.TrimSpace(comboName))
	mk := strings.ToLower(strings.TrimSpace(model))
	m, ok := t.targets[ck]
	if !ok {
		return 0
	}
	st, ok := m[mk]
	if !ok || st.CooldownUntil.IsZero() {
		return 0
	}
	rem := time.Until(st.CooldownUntil)
	if rem <= 0 {
		st.CooldownUntil = time.Time{}
		return 0
	}
	return rem
}

// NextRoundRobinOffset returns and increments the round-robin index for comboName.
func (t *ComboHealthTracker) NextRoundRobinOffset(comboName string, n int) int {
	if t == nil || n <= 1 {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	ck := strings.ToLower(strings.TrimSpace(comboName))
	idx := t.rr[ck]
	t.rr[ck] = idx + 1
	return int(idx % uint64(n))
}

// Reset clears active cooldowns for comboName (or all combos when comboName == "").
func (t *ComboHealthTracker) Reset(comboName string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	ck := strings.ToLower(strings.TrimSpace(comboName))
	if ck == "" {
		for _, m := range t.targets {
			for _, st := range m {
				st.CooldownUntil = time.Time{}
			}
		}
		return
	}
	if m, ok := t.targets[ck]; ok {
		for _, st := range m {
			st.CooldownUntil = time.Time{}
		}
	}
}

// SnapshotAll returns health status keyed by combo name and target identity.
func (t *ComboHealthTracker) SnapshotAll() map[string]map[string]TargetHealth {
	out := make(map[string]map[string]TargetHealth)
	if t == nil {
		return out
	}
	now := time.Now().UTC()
	t.mu.Lock()
	defer t.mu.Unlock()
	for comboName, m := range t.targets {
		sub := make(map[string]TargetHealth, len(m))
		for targetKey, st := range m {
			model, _, _ := strings.Cut(targetKey, "\x1f")
			var remSec int64
			var cdUntil string
			if !st.CooldownUntil.IsZero() {
				rem := st.CooldownUntil.Sub(now)
				if rem > 0 {
					remSec = int64(rem.Seconds()) + 1
					cdUntil = st.CooldownUntil.Format(time.RFC3339)
				}
			}
			sub[targetKey] = TargetHealth{
				Model:                model,
				SuccessCount:         st.SuccessCount,
				FailureCount:         st.FailureCount,
				LastStatus:           st.LastStatus,
				LastError:            st.LastError,
				CooldownUntil:        cdUntil,
				CooldownRemainingSec: remSec,
			}
		}
		out[comboName] = sub
	}
	return out
}

func (p *Instance) handleModelRegister() ([]byte, error) {
	p.mu.RLock()
	st := p.store
	p.mu.RUnlock()

	if st == nil {
		return okEnvelope(ModelRegistrationResponse{Provider: "cpa-coding", Models: []ModelInfo{}})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	routes, err := st.ListComboRoutes(ctx)
	if err != nil {
		return okEnvelope(ModelRegistrationResponse{Provider: "cpa-coding", Models: []ModelInfo{}})
	}

	now := time.Now().Unix()
	models := make([]ModelInfo, 0, len(routes))
	for _, r := range routes {
		if !r.Enabled || !r.HasEnabledTargets() {
			continue
		}
		models = append(models, ModelInfo{
			ID:          r.Name,
			Object:      "model",
			Created:     now,
			OwnedBy:     "cpa-coding",
			Type:        "cpa-coding",
			DisplayName: r.Name,
			Name:        r.Name,
			UserDefined: true,
		})
	}
	return okEnvelope(ModelRegistrationResponse{Provider: "cpa-coding", Models: models})
}

func shouldRouteToVision(ctx context.Context, st *store.Store, requestedModel string, body []byte) (*store.ComboRoute, bool) {
	if st == nil || !parser.HasVisionContent(body) {
		return nil, false
	}
	vcfg, err := st.GetVisionConfig(ctx)
	if err != nil || vcfg == nil || !vcfg.Enabled || len(vcfg.Targets) == 0 {
		return nil, false
	}

	reqNorm := strings.ToLower(strings.TrimSpace(requestedModel))
	for _, t := range vcfg.Targets {
		if t.IsEnabled() && strings.ToLower(strings.TrimSpace(t.Model)) == reqNorm {
			return nil, false
		}
	}
	for _, bp := range vcfg.BypassModels {
		bpNorm := strings.ToLower(strings.TrimSpace(bp))
		if bpNorm != "" && strings.HasPrefix(reqNorm, bpNorm) {
			return nil, false
		}
	}

	return &store.ComboRoute{
		Name:            visionComboKey,
		Strategy:        vcfg.Strategy,
		Targets:         vcfg.Targets,
		MaxAttempts:     vcfg.MaxAttempts,
		RetryStatuses:   vcfg.RetryStatuses,
		CooldownSeconds: vcfg.CooldownSeconds,
		Enabled:         true,
	}, true
}

func (p *Instance) handleModelRoute(payload []byte) ([]byte, error) {
	var req ModelRouteRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return okEnvelope(ModelRouteResponse{Handled: false})
	}

	p.mu.RLock()
	st := p.store
	p.mu.RUnlock()

	if st == nil || strings.TrimSpace(req.RequestedModel) == "" {
		return okEnvelope(ModelRouteResponse{Handled: false})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if vr, ok := shouldRouteToVision(ctx, st, req.RequestedModel, req.Body); ok {
		return okEnvelope(ModelRouteResponse{
			Handled:    true,
			TargetKind: "self",
			Target:     "cpa-coding",
			Reason:     fmt.Sprintf("auto vision %s (%d targets)", vr.Strategy, len(vr.Targets)),
		})
	}

	route, err := st.GetComboRoute(ctx, req.RequestedModel)
	if err != nil || route == nil || !route.Enabled || !route.HasEnabledTargets() {
		return okEnvelope(ModelRouteResponse{Handled: false})
	}

	return okEnvelope(ModelRouteResponse{
		Handled:    true,
		TargetKind: "self",
		Target:     "cpa-coding",
		Reason:     fmt.Sprintf("combo %s (%d targets)", route.Strategy, len(route.Targets)),
	})
}

func (p *Instance) handleExecutorIdentifier() ([]byte, error) {
	return okEnvelope(map[string]string{"identifier": "cpa-coding"})
}

func (p *Instance) lookupRouteAndDeps(model string, body []byte) (*store.ComboRoute, HostCaller, *store.Store, *ComboHealthTracker, error) {
	p.mu.RLock()
	st := p.store
	caller := p.hostCaller
	tracker := p.comboHealth
	p.mu.RUnlock()

	if caller == nil {
		return nil, nil, nil, nil, fmt.Errorf("host callback bridge is unavailable")
	}
	if st == nil {
		return nil, nil, nil, nil, fmt.Errorf("combo route store is unavailable")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if vr, ok := shouldRouteToVision(ctx, st, model, body); ok {
		return vr, caller, st, tracker, nil
	}

	route, err := st.GetComboRoute(ctx, model)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if route == nil || !route.Enabled || !route.HasEnabledTargets() {
		return nil, nil, nil, nil, fmt.Errorf("combo route %q not found or disabled", model)
	}
	return route, caller, st, tracker, nil
}

func (p *Instance) handleExecutorExecute(payload []byte) ([]byte, error) {
	var req ExecutorRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error()), nil
	}

	reqBody := req.OriginalRequest
	if len(reqBody) == 0 {
		reqBody = req.Payload
	}
	route, caller, st, tracker, err := p.lookupRouteAndDeps(req.Model, reqBody)
	if err != nil {
		return errorEnvelope("combo_not_found", err.Error()), nil
	}
	callerScope, _ := req.Metadata["caller_scope"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	route.Stream = false
	attempts := buildAttemptPlan(ctx, route, tracker, st)
	cancel()
	if len(attempts) == 0 {
		return errorEnvelope("combo_no_targets", "no enabled targets in combo route"), nil
	}

	p.mu.RLock()
	flow := p.flow
	p.mu.RUnlock()

	flowKey := correlationKey("", "", req.Metadata)
	if flowKey == "" {
		flowKey = "exec:" + route.Name + ":" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	if flow != nil {
		defer flow.End(flowKey)
	}

	var lastErr *EnvelopeError
	var lastStatus int
	runID, headers := playgroundRun(req.Headers)

attemptLoop:
	for i, target := range attempts {
		legRetries := target.RetriesFor(route)
		for legTry := 0; legTry <= legRetries; legTry++ {
			if legTry > 0 {
				// no_retry_statuses 只跳过「同一条腿」的重试，不能中断整个组合降级链。
				if statusInList(lastStatus, target.NoRetryFor(route)) {
					break
				}
				backoffBeforeRetry(route, lastStatus, legTry)
				log.Printf("[cpa-coding] combo %q (%s) target[%d]=%s retry %d/%d", route.Name, route.Strategy, i, target.Model, legTry, legRetries)
			}
			healthKey := targetHealthKey(target)
			started := time.Now()
			recordAttempt := func(status int, code string) {
				flow.recordPlaygroundAttempt(runID, target.Model, target.Provider, started, status, code)
			}
			if flow != nil {
				flow.Start(flowKey, target.Model, route.Name, req.SourceFormat)
			}
			exitProto := target.Protocol
			if exitProto == "" {
				exitProto = req.Format
			}
			if exitProto == "" {
				exitProto = req.SourceFormat
			}

			hostReqBytes, _ := json.Marshal(HostModelExecutionRequest{
				EntryProtocol:  req.SourceFormat,
				ExitProtocol:   exitProto,
				Model:          target.Model,
				Stream:         false,
				Body:           reqBody,
				Headers:        headers,
				Query:          req.Query,
				Alt:            req.Alt,
				ForcedProvider: target.Provider,
				CallerScope:    callerScope,
				HostCallbackID: req.HostCallbackID,
			})

			rawResp, callErr := callHostWithTimeout(caller, hostReqBytes, target.TimeoutFor(route, false))
			if callErr != nil {
				envErr := toEnvelopeError(callErr)
				if isClientCanceled(envErr.HTTPStatus, envErr.Message) {
					envErr.HTTPStatus = 499
					lastErr = envErr
					lastStatus = lastErr.HTTPStatus
					recordAttempt(499, envErr.Code)
					log.Printf("[cpa-coding] combo %q (%s) target[%d]=%s canceled by client", route.Name, route.Strategy, i, target.Model)
					break attemptLoop
				}
				timedOut := errors.Is(callErr, errTargetTimeout)
				if timedOut {
					envErr = &EnvelopeError{Code: "combo_target_timeout", Message: errTargetTimeout.Error(), HTTPStatus: http.StatusGatewayTimeout}
				}
				lastErr = envErr
				lastStatus = lastErr.HTTPStatus
				recordAttempt(lastErr.HTTPStatus, lastErr.Code)
				recordLegFailure(tracker, route, healthKey, envErr.HTTPStatus, envErr.Message, route.CooldownSeconds)
				log.Printf("[cpa-coding] combo %q (%s) target[%d]=%s failed: %s (status=%d)", route.Name, route.Strategy, i, target.Model, envErr.Message, envErr.HTTPStatus)
				if shouldFallbackStatus(envErr.HTTPStatus, route, true) {
					continue
				}
				// host 回调错误体可能只带 HTTPStatus 字段而没写进 Message，
				// 这里把状态码补进时间线，保证按针对该状态码建冷却。
				if envErr.HTTPStatus == 0 {
					if st := statusFromEnvelopeError(callErr); st > 0 {
						envErr.HTTPStatus = st
						recordLegFailure(tracker, route, healthKey, st, envErr.Message, route.CooldownSeconds)
					}
				}
				break
			}

			var execResp HostModelExecutionResponse
			if err := json.Unmarshal(rawResp, &execResp); err != nil {
				lastErr = &EnvelopeError{Code: "decode_error", Message: err.Error(), HTTPStatus: http.StatusBadGateway}
				lastStatus = lastErr.HTTPStatus
				recordAttempt(lastErr.HTTPStatus, lastErr.Code)
				recordLegFailure(tracker, route, healthKey, http.StatusBadGateway, err.Error(), route.CooldownSeconds)
				continue
			}

			if execResp.StatusCode >= 200 && execResp.StatusCode < 300 {
				if err := validateComboResponse(execResp.Body, route.ResponseValidation); err != nil {
					lastErr = &EnvelopeError{Code: "combo_response_invalid", Message: err.Error(), HTTPStatus: http.StatusBadGateway}
					lastStatus = lastErr.HTTPStatus
					recordAttempt(lastErr.HTTPStatus, lastErr.Code)
					recordLegFailure(tracker, route, healthKey, lastErr.HTTPStatus, lastErr.Message, route.CooldownSeconds)
					log.Printf("[cpa-coding] combo %q (%s) target[%d]=%s rejected by response validation: %s", route.Name, route.Strategy, i, target.Model, err)
					if shouldFallbackStatus(lastErr.HTTPStatus, route, false) {
						continue
					}
					break attemptLoop
				}
				recordAttempt(execResp.StatusCode, "")
				tracker.RecordSuccess(route.Name, healthKey)
				p.mu.RLock()
				cache := p.cache
				cfg := p.cfg
				p.mu.RUnlock()
				if cache != nil {
					logID, captured, wireParsed := cache.RecordResponse(ResponseInterceptRequest{
						Kind:            "execution",
						RequestID:       req.RequestID,
						TraceID:         req.TraceID,
						SourceFormat:    req.SourceFormat,
						Model:           req.Model,
						RequestHeaders:  req.Headers,
						ResponseHeaders: execResp.Headers,
						OriginalRequest: reqBody,
						Body:            execResp.Body,
						StatusCode:      execResp.StatusCode,
						Metadata:        req.Metadata,
					})
					flushCapturedPayloads(st, cfg, logID, captured, wireParsed)
				}
				return okEnvelope(ExecutorResponse{
					Payload: execResp.Body,
					Headers: execResp.Headers,
				})
			}

			lastErr = formatRetryError(execResp.StatusCode, execResp.Body)
			lastStatus = lastErr.HTTPStatus
			if isClientCanceled(execResp.StatusCode, lastErr.Message) {
				lastErr.HTTPStatus = 499
				recordAttempt(499, lastErr.Code)
				log.Printf("[cpa-coding] combo %q (%s) target[%d]=%s returned HTTP 499 (client canceled)", route.Name, route.Strategy, i, target.Model)
				break
			}
			recordAttempt(lastErr.HTTPStatus, lastErr.Code)
			recordLegFailure(tracker, route, healthKey, execResp.StatusCode, lastErr.Message, route.CooldownSeconds)
			log.Printf("[cpa-coding] combo %q (%s) target[%d]=%s returned HTTP %d", route.Name, route.Strategy, i, target.Model, execResp.StatusCode)
			if shouldFallbackStatus(execResp.StatusCode, route, false) {
				continue
			}
			break attemptLoop
		}
	}

	if lastErr == nil {
		lastErr = &EnvelopeError{Code: "combo_exhausted", Message: "all combo targets failed", HTTPStatus: http.StatusBadGateway}
		lastStatus = lastErr.HTTPStatus
	}
	p.mu.RLock()
	cache := p.cache
	cfg := p.cfg
	p.mu.RUnlock()
	if cache != nil && lastErr.Message != "" {
		logID, captured, wireParsed := cache.RecordResponse(ResponseInterceptRequest{
			Kind:            "execution",
			RequestID:       req.RequestID,
			TraceID:         req.TraceID,
			SourceFormat:    req.SourceFormat,
			Model:           req.Model,
			RequestHeaders:  req.Headers,
			OriginalRequest: reqBody,
			Body:            []byte(lastErr.Message),
			StatusCode:      lastErr.HTTPStatus,
			Metadata:        req.Metadata,
		})
		flushCapturedPayloads(st, cfg, logID, captured, wireParsed)
	}
	return marshalEnvelopeError(lastErr), nil
}

func (p *Instance) handleExecutorExecuteStream(payload []byte) ([]byte, error) {
	var req ExecutorRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error()), nil
	}

	reqBody := req.OriginalRequest
	if len(reqBody) == 0 {
		reqBody = req.Payload
	}
	route, caller, st, tracker, err := p.lookupRouteAndDeps(req.Model, reqBody)
	if err != nil {
		return errorEnvelope("combo_not_found", err.Error()), nil
	}
	callerScope, _ := req.Metadata["caller_scope"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	route.Stream = true
	attempts := buildAttemptPlan(ctx, route, tracker, st)
	cancel()
	if len(attempts) == 0 {
		return errorEnvelope("combo_no_targets", "no enabled targets in combo route"), nil
	}

	p.mu.RLock()
	flow := p.flow
	cache := p.cache
	cfg := p.cfg
	p.mu.RUnlock()

	flowKey := correlationKey("", "", req.Metadata)
	if flowKey == "" {
		flowKey = "exec:" + route.Name + ":" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	streamStarted := false
	defer func() {
		if !streamStarted && flow != nil {
			flow.End(flowKey)
		}
	}()

	var lastErr *EnvelopeError
	var lastStatus int
	runID, headers := playgroundRun(req.Headers)

streamLoop:
	for i, target := range attempts {
		legRetries := target.RetriesFor(route)
		for legTry := 0; legTry <= legRetries; legTry++ {
			if legTry > 0 {
				// no_retry_statuses 只跳过「同一条腿」的重试，不能中断整个组合降级链。
				if statusInList(lastStatus, target.NoRetryFor(route)) {
					break
				}
				backoffBeforeRetry(route, lastStatus, legTry)
				log.Printf("[cpa-coding] combo stream %q (%s) target[%d]=%s retry %d/%d", route.Name, route.Strategy, i, target.Model, legTry, legRetries)
			}
			healthKey := targetHealthKey(target)
			started := time.Now()
			recordAttempt := func(status int, code string) {
				flow.recordPlaygroundAttempt(runID, target.Model, target.Provider, started, status, code)
			}
			if flow != nil {
				flow.Start(flowKey, target.Model, route.Name, req.SourceFormat)
			}
			exitProto := target.Protocol
			if exitProto == "" {
				exitProto = req.Format
			}
			if exitProto == "" {
				exitProto = req.SourceFormat
			}

			hostReqBytes, _ := json.Marshal(HostModelExecutionRequest{
				EntryProtocol:  req.SourceFormat,
				ExitProtocol:   exitProto,
				Model:          target.Model,
				Stream:         true,
				Body:           reqBody,
				Headers:        headers,
				Query:          req.Query,
				Alt:            req.Alt,
				ForcedProvider: target.Provider,
				CallerScope:    callerScope,
				HostCallbackID: req.HostCallbackID,
			})

			rawOpen, callErr := openStreamWithTimeout(caller, hostReqBytes, target.TimeoutFor(route, true))
			if callErr != nil {
				envErr := toEnvelopeError(callErr)
				if isClientCanceled(envErr.HTTPStatus, envErr.Message) {
					envErr.HTTPStatus = 499
					lastErr = envErr
					lastStatus = lastErr.HTTPStatus
					recordAttempt(499, envErr.Code)
					log.Printf("[cpa-coding] combo stream %q (%s) target[%d]=%s canceled by client", route.Name, route.Strategy, i, target.Model)
					break streamLoop
				}
				lastErr = envErr
				lastStatus = lastErr.HTTPStatus
				recordAttempt(lastErr.HTTPStatus, lastErr.Code)
				recordLegFailure(tracker, route, healthKey, envErr.HTTPStatus, envErr.Message, route.CooldownSeconds)
				log.Printf("[cpa-coding] combo stream %q (%s) target[%d]=%s failed: %s (status=%d)", route.Name, route.Strategy, i, target.Model, envErr.Message, envErr.HTTPStatus)
				if shouldFallbackStatus(envErr.HTTPStatus, route, true) {
					continue
				}
				break streamLoop
			}

			var openResp HostModelStreamResponse
			if err := json.Unmarshal(rawOpen, &openResp); err != nil || openResp.StreamID == "" {
				lastErr = &EnvelopeError{Code: "decode_error", Message: "invalid host stream response", HTTPStatus: http.StatusBadGateway}
				lastStatus = lastErr.HTTPStatus
				recordAttempt(lastErr.HTTPStatus, lastErr.Code)
				recordLegFailure(tracker, route, healthKey, http.StatusBadGateway, lastErr.Message, route.CooldownSeconds)
				continue
			}

			if openResp.StatusCode >= 400 {
				closeHostModelStream(caller, openResp.StreamID)
				lastErr = &EnvelopeError{
					Code:       "combo_target_failed",
					Message:    fmt.Sprintf("combo target %s returned HTTP %d", target.Model, openResp.StatusCode),
					HTTPStatus: openResp.StatusCode,
				}
				lastStatus = lastErr.HTTPStatus
				if isClientCanceled(openResp.StatusCode, lastErr.Message) {
					lastErr.HTTPStatus = 499
					recordAttempt(499, lastErr.Code)
					break streamLoop
				}
				recordAttempt(lastErr.HTTPStatus, lastErr.Code)
				recordLegFailure(tracker, route, healthKey, openResp.StatusCode, lastErr.Message, route.CooldownSeconds)
				if shouldFallbackStatus(openResp.StatusCode, route, false) {
					continue
				}
				break streamLoop
			}

			firstChunk, err := readFirstChunkWithTimeout(caller, openResp.StreamID, target.TimeoutFor(route, true))
			if err != nil {
				closeHostModelStream(caller, openResp.StreamID)
				timedOut := errors.Is(err, errTargetTimeout)
				if timedOut {
					lastErr := &EnvelopeError{Code: "combo_target_timeout", Message: errTargetTimeout.Error(), HTTPStatus: http.StatusGatewayTimeout}
					recordAttempt(lastErr.HTTPStatus, lastErr.Code)
					recordLegFailure(tracker, route, healthKey, lastErr.HTTPStatus, lastErr.Message, route.CooldownSeconds)
					log.Printf("[cpa-coding] combo stream %q (%s) target[%d]=%s first-chunk timeout", route.Name, route.Strategy, i, target.Model)
					if i+1 < len(attempts) {
						continue
					}
					errBody, _ := json.Marshal(Envelope{OK: false, Error: lastErr})
					emitReq, _ := json.Marshal(HostStreamEmitRequest{StreamID: req.StreamID, Payload: errBody})
					_, _ = caller("host.stream.emit", emitReq)
					closePayload := HostStreamCloseRequest{
						StreamID:    req.StreamID,
						Error:       lastErr.Message,
						ErrorDetail: lastErr,
					}
					closeReq, _ := json.Marshal(closePayload)
					_, _ = caller("host.stream.close", closeReq)
					if flow != nil {
						flow.End(flowKey)
						streamStarted = true
					}
					return okEnvelope(ExecutorStreamResponse{Headers: openResp.Headers})
				}
				lastErr = toEnvelopeError(err)
				lastStatus = lastErr.HTTPStatus
				if isClientCanceled(lastErr.HTTPStatus, lastErr.Message) {
					lastErr.HTTPStatus = 499
					recordAttempt(499, lastErr.Code)
					break streamLoop
				}
				recordAttempt(lastErr.HTTPStatus, lastErr.Code)
				recordLegFailure(tracker, route, healthKey, lastErr.HTTPStatus, lastErr.Message, route.CooldownSeconds)
				if shouldFallbackStatus(lastErr.HTTPStatus, route, true) {
					continue
				}
				break streamLoop
			}

			if route.ResponseValidation != nil {
				first := [][]byte{firstChunk.Payload}
				if err := validateComboResponse([]byte(bytesJoin(first).String()), route.ResponseValidation); err != nil {
					closeHostModelStream(caller, openResp.StreamID)
					lastErr = &EnvelopeError{Code: "combo_response_invalid", Message: err.Error(), HTTPStatus: http.StatusBadGateway}
					lastStatus = lastErr.HTTPStatus
					recordAttempt(lastErr.HTTPStatus, lastErr.Code)
					recordLegFailure(tracker, route, healthKey, lastErr.HTTPStatus, lastErr.Message, route.CooldownSeconds)
					log.Printf("[cpa-coding] combo stream %q (%s) target[%d]=%s rejected by response validation: %s", route.Name, route.Strategy, i, target.Model, err)
					continue
				}
			}

			recordAttempt(openResp.StatusCode, "")
			streamStarted = true
			go func() {
				defer closeHostModelStream(caller, openResp.StreamID)
				if flow != nil {
					defer flow.End(flowKey)
				}
				var bufferedChunks [][]byte
				bufferedBytes := 0
				maxCaptureBytes := 0
				if cache != nil {
					maxCaptureBytes = cache.maxBytes
				}
				onChunk := func(b []byte) {
					if cache == nil || maxCaptureBytes <= 0 || bufferedBytes >= maxCaptureBytes {
						return
					}
					rem := maxCaptureBytes - bufferedBytes
					cp := b
					if len(cp) > rem {
						cp = cp[:rem]
					}
					bufferedChunks = append(bufferedChunks, append([]byte(nil), cp...))
					bufferedBytes += len(cp)
				}
				var deliveredBytes int64
				finished, err := pumpHostStream(caller, openResp.StreamID, req.StreamID, firstChunk, onChunk, target.IdleTimeoutFor(route), &deliveredBytes)
				if !finished {
					return
				}
				// 若首个内容块在 [DONE] 之前到达且只是 keepalive/空体，
				// 把缓冲内容限制在捕获范围内，避免把保活帧误判为有效输出。
				if len(bytesJoin(bufferedChunks).String()) == 0 {
					log.Printf("[cpa-coding] combo stream %q target=%s empty buffered output", route.Name, target.Model)
				}
				closePayload := HostStreamCloseRequest{StreamID: req.StreamID}
				if err != nil {
					detail := toEnvelopeError(err)
					if errors.Is(err, errStreamIdle) {
						detail = &EnvelopeError{Code: "combo_stream_idle_timeout", Message: errStreamIdle.Error(), HTTPStatus: http.StatusGatewayTimeout}
						log.Printf("[cpa-coding] combo stream %q target=%s killed by idle watchdog", route.Name, target.Model)
					}
					if isClientCanceled(detail.HTTPStatus, detail.Message) {
						detail.HTTPStatus = 499
					} else {
						recordLegFailure(tracker, route, healthKey, detail.HTTPStatus, detail.Message, route.CooldownSeconds)
						// 中流失败时内容已部分下发：先发显式截断标记再关流，
						// 让客户端能区分完整回答与截断回答。
						truncBody, _ := json.Marshal(map[string]any{
							"error": map[string]any{
								"message":         "response truncated mid-stream",
								"type":            "server_error",
								"code":            "stream_truncated",
								"truncated":       true,
								"delivered_bytes": deliveredBytes,
							},
						})
						truncPayload := append(append([]byte("data: "), truncBody...), '\n', '\n')
						emitReq, _ := json.Marshal(HostStreamEmitRequest{StreamID: req.StreamID, Payload: truncPayload})
						if _, emitErr := caller("host.stream.emit", emitReq); emitErr != nil {
							log.Printf("[cpa-coding] combo stream %q truncation marker emit failed: %v", route.Name, emitErr)
						}
					}
					closePayload.Error = err.Error()
					closePayload.ErrorDetail = detail
				} else if route.ResponseValidation != nil {
					if err := validateComboResponse([]byte(bytesJoin(bufferedChunks).String()), route.ResponseValidation); err != nil {
						recordLegFailure(tracker, route, healthKey, http.StatusBadGateway, err.Error(), route.CooldownSeconds)
						closePayload.Error = err.Error()
						closePayload.ErrorDetail = &EnvelopeError{Code: "combo_response_invalid", Message: err.Error(), HTTPStatus: http.StatusBadGateway}
					} else {
						tracker.RecordSuccess(route.Name, healthKey)
					}
				} else if route.RequireStreamDone && !streamHasDone(bufferedChunks) {
					msg := "upstream stream ended before [DONE]"
					recordLegFailure(tracker, route, healthKey, http.StatusBadGateway, msg, route.CooldownSeconds)
					closePayload.Error = msg
					closePayload.ErrorDetail = &EnvelopeError{Code: "combo_stream_truncated", Message: msg, HTTPStatus: http.StatusBadGateway}
				} else {
					tracker.RecordSuccess(route.Name, healthKey)
					if cache != nil && len(bufferedChunks) > 0 {
						logID, captured, wireParsed := cache.RecordFallbackStream(
							req.TraceID, req.RequestID, req.Metadata, req.SourceFormat, reqBody, openResp.Headers, bufferedChunks,
						)
						flushCapturedPayloads(st, cfg, logID, captured, wireParsed)
					}
				}
				closeReq, _ := json.Marshal(closePayload)
				_, _ = caller("host.stream.close", closeReq)
			}()

			return okEnvelope(ExecutorStreamResponse{
				Headers: openResp.Headers,
			})
		}
	}

	if lastErr == nil {
		lastErr = &EnvelopeError{Code: "combo_exhausted", Message: "all combo targets failed", HTTPStatus: http.StatusBadGateway}
		lastStatus = lastErr.HTTPStatus
	}
	return marshalEnvelopeError(lastErr), nil
}

// listAvailableModelsLocked requires the caller to hold p.mu for reading.
func (p *Instance) listAvailableModelsLocked(ctx context.Context) ([]AvailableModel, error) {
	caller := p.hostCaller
	st := p.store

	if caller == nil {
		return []AvailableModel{}, nil
	}

	raw, err := caller("host.auth.models", []byte(`{}`))
	if err != nil {
		return nil, err
	}
	var resp HostAuthModelsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}

	comboSet := make(map[string]bool)
	if st != nil {
		if routes, rerr := st.ListComboRoutes(ctx); rerr == nil {
			for _, r := range routes {
				comboSet[strings.ToLower(strings.TrimSpace(r.Name))] = true
			}
		}
	}

	provMap := make(map[string]map[string]bool)
	for _, cred := range resp.Credentials {
		if strings.EqualFold(cred.Provider, "cpa-coding") {
			continue
		}
		for _, m := range cred.Models {
			model := strings.TrimSpace(m)
			if model == "" || comboSet[strings.ToLower(model)] {
				continue
			}
			pm, ok := provMap[model]
			if !ok {
				pm = make(map[string]bool)
				provMap[model] = pm
			}
			if cred.Provider != "" {
				pm[cred.Provider] = true
			}
		}
	}

	out := make([]AvailableModel, 0, len(provMap))
	for model, pm := range provMap {
		provs := make([]string, 0, len(pm))
		for pv := range pm {
			provs = append(provs, pv)
		}
		sort.Strings(provs)
		out = append(out, AvailableModel{Model: model, Providers: provs})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Model) < strings.ToLower(out[j].Model)
	})
	return out, nil
}

func readHostStreamChunk(caller HostCaller, streamID string) (HostModelStreamReadResponse, error) {
	req, _ := json.Marshal(HostModelStreamReadRequest{StreamID: streamID})
	raw, err := caller("host.model.stream_read", req)
	if err != nil {
		return HostModelStreamReadResponse{}, err
	}
	var chunk HostModelStreamReadResponse
	err = json.Unmarshal(raw, &chunk)
	return chunk, err
}

func readFirstHostStreamChunk(caller HostCaller, streamID string) (HostModelStreamReadResponse, error) {
	for {
		chunk, err := readHostStreamChunk(caller, streamID)
		switch {
		case err != nil:
			return chunk, err
		case chunk.Error != "":
			return chunk, errors.New(chunk.Error)
		case len(chunk.Payload) > 0:
			return chunk, nil
		case chunk.Done:
			return chunk, errors.New("upstream stream ended before sending data")
		}
	}
}

// errStreamIdle marks a stream killed by the mid-stream idle watchdog.
var errStreamIdle = errors.New("combo stream idle timeout")

// pumpHostStream returns false when the downstream no longer accepts data.
// idle > 0 enables the mid-stream watchdog: if no new non-empty chunk arrives
// within idle seconds of the last one, the stream is declared stuck and the
// caller records a failure and closes the downstream stream with an error.
func pumpHostStream(caller HostCaller, upstreamID, downstreamID string, chunk HostModelStreamReadResponse, onChunk func([]byte), idle time.Duration, delivered *int64) (bool, error) {
	lastData := time.Now()
	for {
		if len(chunk.Payload) > 0 {
			lastData = time.Now()
			if delivered != nil {
				*delivered += int64(len(chunk.Payload))
			}
			if onChunk != nil {
				onChunk(chunk.Payload)
			}
			req, _ := json.Marshal(HostStreamEmitRequest{StreamID: downstreamID, Payload: chunk.Payload})
			if _, err := caller("host.stream.emit", req); err != nil {
				return false, err
			}
		}
		if chunk.Error != "" {
			return true, errors.New(chunk.Error)
		}
		if chunk.Done {
			return true, nil
		}
		var err error
		chunk, err = readChunkWithIdleTimeout(caller, upstreamID, idle, &lastData)
		if err != nil {
			return true, err
		}
	}
}

// readChunkWithIdleTimeout wraps a single blocking chunk read with the idle
// watchdog. The host read may block forever on a stuck upstream, so it runs in
// a goroutine and the select enforces the gap since the last data chunk.
// Empty chunks (keepalive comments etc.) do not reset the watchdog. A zero
// idle disables the watchdog (plain blocking read).
func readChunkWithIdleTimeout(caller HostCaller, streamID string, idle time.Duration, lastData *time.Time) (HostModelStreamReadResponse, error) {
	if idle <= 0 {
		return readHostStreamChunk(caller, streamID)
	}
	deadline := lastData.Add(idle)
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return HostModelStreamReadResponse{}, errStreamIdle
	}
	type result struct {
		chunk HostModelStreamReadResponse
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		chunk, err := readHostStreamChunk(caller, streamID)
		ch <- result{chunk: chunk, err: err}
	}()
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.chunk, r.err
	case <-timer.C:
		return HostModelStreamReadResponse{}, errStreamIdle
	}
}

func closeHostModelStream(caller HostCaller, streamID string) {
	if streamID == "" {
		return
	}
	req, _ := json.Marshal(HostModelStreamCloseRequest{StreamID: streamID})
	_, _ = caller("host.model.stream_close", req)
}

func buildAttemptPlan(ctx context.Context, route *store.ComboRoute, tracker *ComboHealthTracker, st *store.Store) []store.ComboTarget {
	if route == nil || len(route.Targets) == 0 {
		return nil
	}

	var healthy []store.ComboTarget
	type coolingItem struct {
		target store.ComboTarget
		rem    time.Duration
	}
	var cooling []coolingItem

	for _, t := range route.Targets {
		if !t.IsEnabled() || strings.TrimSpace(t.Model) == "" {
			continue
		}
		if !t.AllowsShape(route.Stream) || !shapeAllowed(route, t.Model, route.Stream) {
			continue
		}
		if rem := tracker.CooldownRemaining(route.Name, targetHealthKey(t)); rem > 0 {
			cooling = append(cooling, coolingItem{target: t, rem: rem})
		} else {
			healthy = append(healthy, t)
		}
	}

	switch strings.ToLower(strings.TrimSpace(route.Strategy)) {
	case "round-robin":
		if len(healthy) > 1 {
			off := tracker.NextRoundRobinOffset(route.Name, len(healthy))
			rotated := make([]store.ComboTarget, len(healthy))
			for i := range healthy {
				rotated[i] = healthy[(i+off)%len(healthy)]
			}
			healthy = rotated
		}
	case "random":
		if len(healthy) > 1 {
			rand.Shuffle(len(healthy), func(i, j int) {
				healthy[i], healthy[j] = healthy[j], healthy[i]
			})
		}
	case "weighted":
		if len(healthy) > 1 {
			healthy = weightedPermutation(healthy)
		}
	case "least-cost":
		if len(healthy) > 1 && st != nil {
			if catalog, err := st.ListPricing(ctx); err == nil && len(catalog) > 0 {
				costOf := func(model string) (float64, bool) {
					if m, ok := pricing.Match(model, catalog); ok {
						return m.InputPer1M + m.OutputPer1M, true
					}
					return 0, false
				}
				sort.SliceStable(healthy, func(i, j int) bool {
					ci, oki := costOf(healthy[i].Model)
					cj, okj := costOf(healthy[j].Model)
					if oki != okj {
						return oki
					}
					if !oki {
						return false
					}
					return ci < cj
				})
			}
		}
	}

	// Cooling targets are sorted soonest-to-recover and kept only as last-resort fallback.
	if len(cooling) > 1 {
		sort.SliceStable(cooling, func(i, j int) bool {
			return cooling[i].rem < cooling[j].rem
		})
	}
	ordered := make([]store.ComboTarget, 0, len(healthy)+len(cooling))
	ordered = append(ordered, healthy...)
	for _, c := range cooling {
		ordered = append(ordered, c.target)
	}

	maxAttempts := route.MaxAttempts
	if maxAttempts <= 0 || maxAttempts > len(ordered) {
		maxAttempts = len(ordered)
	}
	return ordered[:maxAttempts]
}

func weightedPermutation(items []store.ComboTarget) []store.ComboTarget {
	pool := make([]store.ComboTarget, len(items))
	copy(pool, items)
	out := make([]store.ComboTarget, 0, len(pool))
	for len(pool) > 0 {
		total := 0
		for _, t := range pool {
			w := t.Weight
			if w <= 0 {
				w = 100
			}
			total += w
		}
		pick := rand.IntN(total)
		acc := 0
		chosen := 0
		for i, t := range pool {
			w := t.Weight
			if w <= 0 {
				w = 100
			}
			acc += w
			if pick < acc {
				chosen = i
				break
			}
		}
		out = append(out, pool[chosen])
		pool = append(pool[:chosen], pool[chosen+1:]...)
	}
	return out
}

func isClientCanceled(status int, msg string) bool {
	if status == 499 {
		return true
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "context canceled") || strings.Contains(lower, "client closed")
}

func shouldRetryCombo(status int, retryStatuses []int, onUnknownErr bool) bool {
	if status == 0 {
		return onUnknownErr
	}
	if len(retryStatuses) == 0 {
		retryStatuses = []int{403, 429, 500, 502, 503}
	}
	for _, s := range retryStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// shouldFallbackStatus resolves whether a host status moves the combo to the next
// target. no_fallback_statuses takes precedence over retry_statuses; 5xx always
// fails over unless explicitly excluded, so a transient upstream fault is never
// passed through simply because a whitelist was narrow.
func shouldFallbackStatus(status int, route *store.ComboRoute, onUnknownErr bool) bool {
	if status <= 0 {
		return onUnknownErr
	}
	for _, s := range route.NoFallbackStatuses {
		if s == status {
			return false
		}
	}
	if shouldRetryCombo(status, route.RetryStatuses, onUnknownErr) {
		return true
	}
	return status >= 500 && status <= 599
}

// statusInList reports whether status appears in list.
func statusInList(status int, list []int) bool {
	for _, s := range list {
		if s == status {
			return true
		}
	}
	return false
}

// effectiveCooldown returns the status-specific cooldown, or the route default.
func effectiveCooldown(route *store.ComboRoute, status int) int {
	if route != nil {
		if sec, ok := route.CooldownByStatus[status]; ok && sec >= 0 {
			return sec
		}
		return route.CooldownSeconds
	}
	return 0
}

// recordLegFailure records a failure with the status-specific cooldown.
func recordLegFailure(tracker *ComboHealthTracker, route *store.ComboRoute, model string, status int, errMsg string, _ int) {
	tracker.RecordFailure(route.Name, model, status, errMsg, effectiveCooldown(route, status))
}

// backoffBeforeRetry sleeps an exponential delay when the last failure status
// is eligible for backoff. Base/max come from the route (0 = disabled).
func backoffBeforeRetry(route *store.ComboRoute, prevStatus int, legTry int) {
	if route == nil || !statusInList(prevStatus, route.BackoffStatuses) {
		return
	}
	base := route.BackoffBaseMS
	maxMS := route.BackoffMaxMS
	if base <= 0 || maxMS <= 0 {
		return
	}
	delay := base
	for i := 1; i < legTry; i++ {
		delay *= 2
		if delay >= maxMS {
			delay = maxMS
			break
		}
	}
	if delay > maxMS {
		delay = maxMS
	}
	time.Sleep(time.Duration(delay) * time.Millisecond)
}

// shapeAllowed applies route-level stream/nonstream target restrictions.
func shapeAllowed(route *store.ComboRoute, model string, stream bool) bool {
	if route == nil {
		return true
	}
	in := func(list []string) bool {
		for _, m := range list {
			if strings.EqualFold(strings.TrimSpace(m), strings.TrimSpace(model)) {
				return true
			}
		}
		return false
	}
	if stream && in(route.NonStreamOnlyTargets) {
		return false
	}
	if !stream && in(route.StreamOnlyTargets) {
		return false
	}
	return true
}

var errTargetTimeout = errors.New("combo target timeout")
var errResponseValidation = errors.New("combo response validation failed")

// callHostWithTimeout bounds a single host.model.execute call. A timed-out call
// stops the combo from waiting on a hung upstream leg.
func callHostWithTimeout(caller HostCaller, payload []byte, limit time.Duration) ([]byte, error) {
	if limit <= 0 {
		return caller("host.model.execute", payload)
	}
	type result struct {
		raw []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		raw, err := caller("host.model.execute", payload)
		ch <- result{raw: raw, err: err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.raw, r.err
	case <-timer.C:
		return nil, errTargetTimeout
	}
}

// openStreamWithTimeout bounds the host.model.execute_stream call: some upstream
// hangs never return headers, which would otherwise block the combo before the
// first-chunk stage is ever reached.
func openStreamWithTimeout(caller HostCaller, payload []byte, limit time.Duration) ([]byte, error) {
	if limit <= 0 {
		return caller("host.model.execute_stream", payload)
	}
	type result struct {
		raw []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		raw, err := caller("host.model.execute_stream", payload)
		ch <- result{raw: raw, err: err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.raw, r.err
	case <-timer.C:
		return nil, errTargetTimeout
	}
}

// readFirstChunkWithTimeout bounds the wait for the first non-empty stream chunk.
func readFirstChunkWithTimeout(caller HostCaller, streamID string, limit time.Duration) (HostModelStreamReadResponse, error) {
	if limit <= 0 {
		return readFirstHostStreamChunk(caller, streamID)
	}
	type result struct {
		chunk HostModelStreamReadResponse
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		chunk, err := readFirstHostStreamChunk(caller, streamID)
		ch <- result{chunk: chunk, err: err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.chunk, r.err
	case <-timer.C:
		return HostModelStreamReadResponse{}, errTargetTimeout
	}
}

// validateComboResponse checks an HTTP 200 body against the route's declarative
// response validation rules. Chat Completions, Anthropic Messages, Responses API
// and plain SSE text are all supported on a best-effort basis.
func validateComboResponse(body []byte, cfg *store.ResponseValidationConfig) error {
	if cfg == nil || len(body) == 0 {
		return nil
	}
	content := extractComboContent(body)
	if cfg.MinContentLength > 0 && len(strings.TrimSpace(content)) < cfg.MinContentLength {
		return fmt.Errorf("%w: content shorter than %d chars", errResponseValidation, cfg.MinContentLength)
	}
	for _, forbidden := range cfg.ForbiddenSubstrings {
		if strings.Contains(content, forbidden) || strings.Contains(string(body), forbidden) {
			return fmt.Errorf("%w: forbidden substring %q", errResponseValidation, forbidden)
		}
	}
	for _, required := range cfg.RequiredSubstrings {
		if !strings.Contains(content, required) {
			return fmt.Errorf("%w: missing required substring %q", errResponseValidation, required)
		}
	}
	return nil
}

func extractComboContent(body []byte) string {
	var obj map[string]any
	if json.Unmarshal(body, &obj) != nil {
		return string(body)
	}
	var parts []string
	if choices, ok := obj["choices"].([]any); ok {
		for _, c := range choices {
			cm, _ := c.(map[string]any)
			msg, _ := cm["message"].(map[string]any)
			if s, ok := msg["content"].(string); ok {
				parts = append(parts, s)
			}
		}
	}
	if arr, ok := obj["content"].([]any); ok {
		for _, c := range arr {
			cm, _ := c.(map[string]any)
			if s, ok := cm["text"].(string); ok {
				parts = append(parts, s)
			}
		}
	}
	if s, ok := obj["output_text"].(string); ok {
		parts = append(parts, s)
	}
	if len(parts) > 0 {
		return strings.Join(parts, "")
	}
	return string(body)
}

// streamHasDone detects the OpenAI SSE [DONE] sentinel in a buffered stream.
func streamHasDone(chunks [][]byte) bool {
	buf := bytesJoin(chunks)
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:")) == "[DONE]" {
			return true
		}
	}
	return false
}

func bytesJoin(chunks [][]byte) *strings.Builder {
	var buf strings.Builder
	for _, c := range chunks {
		buf.Write(c)
	}
	return &buf
}

func toEnvelopeError(err error) *EnvelopeError {
	if err == nil {
		return nil
	}
	var envErr *EnvelopeError
	if errors.As(err, &envErr) && envErr != nil {
		return envErr
	}
	return &EnvelopeError{
		Code:       "host_error",
		Message:    err.Error(),
		HTTPStatus: http.StatusBadGateway,
	}
}

func statusFromEnvelopeError(err error) int {
	if err == nil {
		return 0
	}
	var envErr *EnvelopeError
	if errors.As(err, &envErr) && envErr != nil {
		return envErr.HTTPStatus
	}
	return 0
}

func marshalEnvelopeError(e *EnvelopeError) []byte {
	raw, _ := json.Marshal(Envelope{OK: false, Error: e})
	return raw
}
