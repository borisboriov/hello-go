package domain

import "testing"

func TestRejectNUL(t *testing.T) {
	for _, value := range []Validatable{Budget{Category: "a\x00", Limit: 1}, Transaction{Category: "a\x00", Amount: 1}, Transaction{Category: "a", Description: "b\x00", Amount: 1}} {
		if value.Validate() == nil {
			t.Fatalf("accepted NUL: %#v", value)
		}
	}
}

func TestLimitPercent(t *testing.T) {
	for _, tt := range []struct {
		amount, limit int64
		want          float64
	}{
		{3000, 10000, 30},
		{0, 10000, 0},
		{10000, 10000, 100},
		{15000, 10000, 150},
		{1, 3, 33.33},
		{2, 3, 66.67},
		{175, 600, 29.17},
		{1, 10000, 0.01},
		{1, 20000, 0.01}, // 0,005 округляется вверх
		{1, 20001, 0},
		{99999999999999, 1, 9999999999999900},
	} {
		if got := LimitPercent(tt.amount, tt.limit); got != tt.want {
			t.Errorf("LimitPercent(%d, %d)=%v, want %v", tt.amount, tt.limit, got, tt.want)
		}
	}
}

func TestCacheKeysIncludeOwner(t *testing.T) {
	if BudgetsCacheKey(5) != "budgets:user:5" || ReportCacheKey(5, "2026-01-01", "2026-01-31") != "report:summary:v2:user:5:2026-01-01:2026-01-31" {
		t.Fatal(BudgetsCacheKey(5), ReportCacheKey(5, "2026-01-01", "2026-01-31"))
	}
	if ReportCachePrefix(5) == ReportCachePrefix(50)[:len(ReportCachePrefix(5))] {
		t.Fatal("owner prefixes must not overlap")
	}
}
