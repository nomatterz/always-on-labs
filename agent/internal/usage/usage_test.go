package usage

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestTokensAreSummed(t *testing.T) {
	c := used(t, Limit{}, 1)
	c.Tokens("m", 10, 5)
	c.Tokens("m", 1, 1)
	if got := c.Today()["m"]; got.InputTokens != 11 || got.OutputTokens != 6 {
		t.Errorf("got %+v", got)
	}
}

func TestNilCounterCountsNothing(t *testing.T) {
	var c *Counter
	if err := c.Request(t.Context(), "m"); err != nil {
		t.Fatal(err)
	}
	c.Tokens("m", 1, 1)
	if got := c.Today(); len(got) != 0 {
		t.Errorf("got %v, want nothing", got)
	}
}

func TestModelsAreCountedSeparately(t *testing.T) {
	c := used(t, Limit{}, 1)
	if err := c.Request(t.Context(), "other"); err != nil {
		t.Fatal(err)
	}
	if got := c.Today()["m"].Requests; got != 1 {
		t.Errorf("got %d requests, want 1", got)
	}
}

func TestNewDayStartsAtZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := used(t, Limit{RequestsPerDay: 1}, 1)
		time.Sleep(24 * time.Hour)
		if err := c.Request(t.Context(), "m"); err != nil {
			t.Error(err)
		}
	})
}

func TestDailyLimitRefusesRequest(t *testing.T) {
	c := used(t, Limit{RequestsPerDay: 2}, 2)
	if err := c.Request(t.Context(), "m"); err == nil {
		t.Error("got no error")
	}
}

func TestRequestWaitsForLimitPerMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		used(t, Limit{RequestsPerMinute: 2}, 3)
		if got := time.Since(start); got != time.Minute {
			t.Errorf("waited %s, want 1m", got)
		}
	})
}

func TestRequestWaitsForTokensPerMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := used(t, Limit{TokensPerMinute: 100}, 1)
		c.Tokens("m", 90, 10)
		start := time.Now()
		if err := c.Request(t.Context(), "m"); err != nil || time.Since(start) != time.Minute {
			t.Errorf("got error %v after %s, want none after 1m", err, time.Since(start))
		}
	})
}

func TestRequestDoesNotWaitInVain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := used(t, Limit{RequestsPerMinute: 1}, 1)
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		if err := c.Request(ctx, "m"); err == nil || time.Since(start) != 0 {
			t.Errorf("got error %v after %s, want one at once", err, time.Since(start))
		}
	})
}

func TestLimitOfStarIsForOtherModels(t *testing.T) {
	l := Limits{"*": {RequestsPerDay: 1}, "m": {RequestsPerDay: 2}}
	if got := l.of("other").RequestsPerDay; got != 1 {
		t.Errorf("got %d, want 1", got)
	}
}

func TestLimitsAreParsed(t *testing.T) {
	l := Limits{}
	if err := l.Set("m=rpm:1,tpm:2,rpd:3"); err != nil || l["m"] != (Limit{1, 2, 3}) {
		t.Errorf("got %v and error %v", l, err)
	}
}

func TestInvalidLimitsAreRefused(t *testing.T) {
	for _, s := range []string{"rpm:1", "m=rpm", "m=rpm:-1", "m=rps:1"} {
		if err := (Limits{}).Set(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

func used(t *testing.T, limit Limit, requests int) *Counter {
	t.Helper()
	c := &Counter{Limits: Limits{"m": limit}}
	for range requests {
		if err := c.Request(t.Context(), "m"); err != nil {
			t.Fatal(err)
		}
	}
	return c
}
