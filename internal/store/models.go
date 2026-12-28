package store

import "strings"

import "time"

// RequestLog represents a complete proxied request and response record stored in SQLite.
type RequestLog struct {
	ID               int64   `json:"id"`
	CreatedAt        string  `json:"created_at"`
	Method           string  `json:"method"`
	Path             string  `json:"path"`
	Protocol         string  `json:"protocol"`
	Provider         string  `json:"provider"`
	AuthID           string  `json:"auth_id"`
	Model            string  `json:"model"`
	APIKeyMasked     string  `json:"api_key_masked"`
	StatusCode       int     `json:"status_code"`
	IsStream         bool    `json:"is_stream"`
	LatencyMs        int64   `json:"latency_ms"`
	TTFTMs           int64   `json:"ttft_ms"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavingsUSD  float64 `json:"cache_savings_usd"`
	RequestHeaders   string  `json:"request_headers"`
	RequestBody      string  `json:"request_body"`
	ResponseHeaders  string  `json:"response_headers"`
	ResponseBody     string  `json:"response_body"`
	ResponseText     string  `json:"response_text"`
	ErrorMessage     string  `json:"error_message"`
}

// RequestLogListItem is a lightweight projection of RequestLog without raw headers/bodies.
type RequestLogListItem struct {
	ID               int64   `json:"id"`
	CreatedAt        string  `json:"created_at"`
	Method           string  `json:"method"`
	Path             string  `json:"path"`
	Protocol         string  `json:"protocol"`
	Provider         string  `json:"provider"`
	AuthID           string  `json:"auth_id"`
	Model            string  `json:"model"`
	APIKeyMasked     string  `json:"api_key_masked"`
	StatusCode       int     `json:"status_code"`
	IsStream         bool    `json:"is_stream"`
	LatencyMs        int64   `json:"latency_ms"`
	TTFTMs           int64   `json:"ttft_ms"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavingsUSD  float64 `json:"cache_savings_usd"`
	ErrorMessage     string  `json:"error_message"`
}

// OverviewStats aggregates metrics across a time window.
type OverviewStats struct {
	TotalRequests         int64   `json:"total_requests"`
	ErrorCount            int64   `json:"error_count"`
	TotalInputTokens      int64   `json:"total_input_tokens"`
	TotalOutputTokens     int64   `json:"total_output_tokens"`
	TotalCacheReadTokens  int64   `json:"total_cache_read_tokens"`
	TotalCacheWriteTokens int64   `json:"total_cache_write_tokens"`
	TotalReasoningTokens  int64   `json:"total_reasoning_tokens"`
	TotalTokens           int64   `json:"total_tokens"`
	TotalCostUSD          float64 `json:"total_cost_usd"`
	TotalCacheSavingsUSD  float64 `json:"total_cache_savings_usd"`
	CacheHitRate          float64 `json:"cache_hit_rate"`
	AvgLatencyMs          float64 `json:"avg_latency_ms"`
	AvgTTFTMs             float64 `json:"avg_ttft_ms"`
}

// TimeSeriesPoint represents aggregated tokens, cost, and request counts for a time bucket.
type TimeSeriesPoint struct {
	Bucket           string  `json:"bucket"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavingsUSD  float64 `json:"cache_savings_usd"`
}

// ModelBreakdown summarizes usage and cost per model.
type ModelBreakdown struct {
	Model            string  `json:"model"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavingsUSD  float64 `json:"cache_savings_usd"`
	CacheHitRate     float64 `json:"cache_hit_rate"`
	AvgLatencyMs     float64 `json:"avg_latency_ms"`
}

// ProviderBreakdown summarizes usage and cost per upstream provider.
type ProviderBreakdown struct {
	Provider         string  `json:"provider"`
	ModelsCount      int64   `json:"models_count"`
	Requests         int64   `json:"requests"`
	Errors           int64   `json:"errors"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavingsUSD  float64 `json:"cache_savings_usd"`
	CacheHitRate     float64 `json:"cache_hit_rate"`
	AvgLatencyMs     float64 `json:"avg_latency_ms"`
}

// QueryFilter specifies filter and pagination parameters for listing request logs.
type QueryFilter struct {
	Query       string
	Model       string
	Provider    string
	Protocol    string
	StatusGroup string // "", "2xx", "4xx", "5xx", "err"
	Since       *time.Time
	Until       *time.Time
	Limit       int
	Offset      int
}

// ComboTarget represents one fallback hop inside a combo router chain.
type ComboTarget struct {
	Model    string `json:"model" yaml:"model"`
	Weight   int    `json:"weight" yaml:"weight,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Protocol string `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	// Per-leg timeout overrides (0 = inherit route-level value, -1 = explicitly off).
	AttemptTimeoutSeconds   int `json:"attempt_timeout_seconds,omitempty" yaml:"attempt_timeout_seconds,omitempty"`
	FirstByteTimeoutSeconds int `json:"first_byte_timeout_seconds,omitempty" yaml:"first_byte_timeout_seconds,omitempty"`
	// Per-leg stream idle watchdog override (0 = inherit, -1 = off): kill the
	// stream when no new chunk arrives within N seconds after the first chunk.
	IdleTimeoutSeconds int `json:"idle_timeout_seconds,omitempty" yaml:"idle_timeout_seconds,omitempty"`
	// Per-leg retry count override (nil = inherit route default): extra tries on
	// the same leg before falling through to the next one.
	RetriesPerLeg *int `json:"retries_per_leg,omitempty" yaml:"retries_per_leg,omitempty"`
	// Per-leg status codes that skip same-leg retry (empty = inherit route default).
	NoRetryStatuses []int `json:"no_retry_statuses,omitempty" yaml:"no_retry_statuses,omitempty"`
	// Per-leg request-shape restriction: "stream" / "nonstream" / "" (both).
	RequestShape string `json:"request_shape,omitempty" yaml:"request_shape,omitempty"`
}

// TimeoutFor returns the effective timeout for this leg: leg override first,
// then route default; -1 explicitly disables the timeout.
func (t ComboTarget) TimeoutFor(route *ComboRoute, stream bool) time.Duration {
	sec := t.FirstByteTimeoutSeconds
	if !stream {
		sec = t.AttemptTimeoutSeconds
	}
	if sec == 0 && route != nil {
		sec = route.AttemptTimeoutSeconds
		if stream {
			sec = route.FirstByteTimeoutSeconds
		}
	}
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// IdleTimeoutFor returns the effective mid-stream idle watchdog: leg override
// first, then route default; <= 0 disables the watchdog.
func (t ComboTarget) IdleTimeoutFor(route *ComboRoute) time.Duration {
	sec := t.IdleTimeoutSeconds
	if sec == 0 && route != nil {
		sec = route.IdleTimeoutSeconds
	}
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// RetriesFor returns the extra tries for this leg: leg override first, then
// the route default. Negative values are clamped to 0 upstream.
func (t ComboTarget) RetriesFor(route *ComboRoute) int {
	if t.RetriesPerLeg != nil {
		if *t.RetriesPerLeg < 0 {
			return 0
		}
		return *t.RetriesPerLeg
	}
	if route != nil && route.RetriesPerLeg > 0 {
		return route.RetriesPerLeg
	}
	return 0
}

// NoRetryFor returns the effective status codes that must skip same-leg retry.
func (t ComboTarget) NoRetryFor(route *ComboRoute) []int {
	if len(t.NoRetryStatuses) > 0 {
		return t.NoRetryStatuses
	}
	if route != nil {
		return route.NoRetryStatuses
	}
	return nil
}

// AllowsShape reports whether this target may serve the given request shape.
func (t ComboTarget) AllowsShape(stream bool) bool {
	switch strings.ToLower(strings.TrimSpace(t.RequestShape)) {
	case "stream":
		return stream
	case "nonstream", "non-stream":
		return !stream
	default:
		return true
	}
}

// IsEnabled reports whether this target is active (nil defaults to true).
func (t ComboTarget) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// ComboRoute defines a virtual model alias backed by an ordered fallback chain of targets.
type ComboRoute struct {
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	Strategy        string        `json:"strategy"`
	Targets         []ComboTarget `json:"targets"`
	MaxAttempts     int           `json:"max_attempts"`
	RetryStatuses   []int         `json:"retry_statuses"`
	CooldownSeconds int           `json:"cooldown_seconds"`
	// AttemptTimeoutSeconds bounds a single non-streaming host call (0 = off).
	AttemptTimeoutSeconds int `json:"attempt_timeout_seconds,omitempty"`
	// FirstByteTimeoutSeconds bounds the wait for the first non-empty stream chunk (0 = off).
	FirstByteTimeoutSeconds int `json:"first_byte_timeout_seconds,omitempty"`
	// NoFallbackStatuses removes statuses from the fallback whitelist (takes precedence).
	NoFallbackStatuses []int `json:"no_fallback_statuses,omitempty"`
	// ResponseValidation rejects a 200 response that looks like an upstream refusal/notice.
	ResponseValidation *ResponseValidationConfig `json:"response_validation,omitempty"`
	// RequireStreamDone marks a stream without the [DONE] sentinel as a failed target.
	RequireStreamDone bool `json:"require_stream_done,omitempty"`
	// IdleTimeoutSeconds kills a stream when no new chunk arrives for N seconds
	// after the first chunk (0 = off). Partial content is already delivered, so
	// the request fails with 502 instead of switching legs.
	IdleTimeoutSeconds int `json:"idle_timeout_seconds,omitempty"`
	// RetriesPerLeg is the extra retry count applied to each leg before moving on
	// (0 = one try per leg).
	RetriesPerLeg int `json:"retries_per_leg,omitempty"`
	// NoRetryStatuses skips same-leg retry for deterministic errors (400/401/403/530...).
	NoRetryStatuses []int `json:"no_retry_statuses,omitempty"`
	// BackoffStatuses are eligible for exponential backoff between same-leg retries.
	BackoffStatuses []int `json:"backoff_statuses,omitempty"`
	// BackoffBaseMS / BackoffMaxMS bound the exponential delay (0 = no backoff).
	BackoffBaseMS int `json:"backoff_base_ms,omitempty"`
	BackoffMaxMS  int `json:"backoff_max_ms,omitempty"`
	// CooldownByStatus overrides route cooldown seconds for specific status codes.
	CooldownByStatus map[int]int `json:"cooldown_by_status,omitempty"`
	// StreamOnlyTargets / NonStreamOnlyTargets restrict model names by request shape.
	StreamOnlyTargets    []string `json:"stream_only_targets,omitempty"`
	NonStreamOnlyTargets []string `json:"nonstream_only_targets,omitempty"`
	// Stream is a transient per-request flag used by buildAttemptPlan (not persisted).
	Stream    bool   `json:"-"`
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at"`
}

// ResponseValidationConfig defines declarative response-body checks that turn a
// deceptive HTTP 200 (e.g. an upstream "access restricted" notice) into a failed
// attempt so the combo can fall through to the next target.
type ResponseValidationConfig struct {
	ForbiddenSubstrings []string `json:"forbidden_substrings,omitempty"`
	RequiredSubstrings  []string `json:"required_substrings,omitempty"`
	MinContentLength    int      `json:"min_content_length,omitempty"`
}

// AdvancedConfig holds the route-level resilience/shaping options serialized
// into combo_routes.advanced_json so fields can evolve without schema churn.
type AdvancedConfig struct {
	NoRetryStatuses      []int       `json:"no_retry_statuses,omitempty"`
	BackoffStatuses      []int       `json:"backoff_statuses,omitempty"`
	BackoffBaseMS        int         `json:"backoff_base_ms,omitempty"`
	BackoffMaxMS         int         `json:"backoff_max_ms,omitempty"`
	CooldownByStatus     map[int]int `json:"cooldown_by_status,omitempty"`
	StreamOnlyTargets    []string    `json:"stream_only_targets,omitempty"`
	NonStreamOnlyTargets []string    `json:"nonstream_only_targets,omitempty"`
}

// Advanced returns this route's advanced config (empty when unset).
func (r ComboRoute) Advanced() AdvancedConfig {
	return AdvancedConfig{
		NoRetryStatuses:      r.NoRetryStatuses,
		BackoffStatuses:      r.BackoffStatuses,
		BackoffBaseMS:        r.BackoffBaseMS,
		BackoffMaxMS:         r.BackoffMaxMS,
		CooldownByStatus:     r.CooldownByStatus,
		StreamOnlyTargets:    r.StreamOnlyTargets,
		NonStreamOnlyTargets: r.NonStreamOnlyTargets,
	}
}

// SetAdvanced applies an advanced config onto the route fields.
func (r *ComboRoute) SetAdvanced(a AdvancedConfig) {
	r.NoRetryStatuses = a.NoRetryStatuses
	r.BackoffStatuses = a.BackoffStatuses
	r.BackoffBaseMS = a.BackoffBaseMS
	r.BackoffMaxMS = a.BackoffMaxMS
	r.CooldownByStatus = a.CooldownByStatus
	r.StreamOnlyTargets = a.StreamOnlyTargets
	r.NonStreamOnlyTargets = a.NonStreamOnlyTargets
}

// HasEnabledTargets reports whether the route has a usable target.
func (r ComboRoute) HasEnabledTargets() bool {
	for _, target := range r.Targets {
		if target.IsEnabled() && strings.TrimSpace(target.Model) != "" {
			return true
		}
	}
	return false
}

// VisionConfig configures automatic routing of image/vision requests to vision-capable models.
type VisionConfig struct {
	Enabled         bool          `json:"enabled" yaml:"enabled"`
	Strategy        string        `json:"strategy" yaml:"strategy"`
	Targets         []ComboTarget `json:"targets" yaml:"targets"`
	BypassModels    []string      `json:"bypass_models" yaml:"bypass_models"`
	MaxAttempts     int           `json:"max_attempts" yaml:"max_attempts"`
	RetryStatuses   []int         `json:"retry_statuses" yaml:"retry_statuses"`
	CooldownSeconds int           `json:"cooldown_seconds" yaml:"cooldown_seconds"`
	UpdatedAt       string        `json:"updated_at"`
}
