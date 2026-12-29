package v8plugin

import (
	"encoding/json"
	"testing"

	"cpadashboard/internal/store"
)

// no_retry_statuses 必须只跳过同腿重试，不能阻断组合降级到下一条腿。
func TestNoRetryStatusesStillFallbackToNextLeg(t *testing.T) {
	route := &store.ComboRoute{
		Name:             "free",
		Strategy:         "priority",
		RetryStatuses:    []int{400, 401, 402, 403, 404, 429, 500, 502, 503, 504},
		NoRetryStatuses:  []int{400, 401, 402, 403, 404, 530},
		RetriesPerLeg:    1,
		CooldownByStatus: map[int]int{},
	}
	if !shouldFallbackStatus(401, route, false) {
		t.Fatal("401 should fallback")
	}
	if !shouldFallbackStatus(402, route, false) {
		t.Fatal("402 should fallback")
	}
	if !statusInList(401, route.NoRetryStatuses) {
		t.Fatal("401 should be no-retry for same leg")
	}
}

func TestNoRetryStatusesAdvancedJSON(t *testing.T) {
	var a store.AdvancedConfig
	if err := json.Unmarshal([]byte(`{"no_retry_statuses":[400,401,402,403,404,530]}`), &a); err != nil {
		t.Fatal(err)
	}
	r := &store.ComboRoute{}
	r.SetAdvanced(a)
	if len(r.NoRetryStatuses) != 6 {
		t.Fatalf("expected 6 no_retry statuses, got %v", r.NoRetryStatuses)
	}
}
