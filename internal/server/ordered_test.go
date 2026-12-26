package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/magnusfroste/sluss/internal/health"
	"github.com/magnusfroste/sluss/internal/provider"
)

// silentAdapter accepts the request and never answers, as a hung server does.
type silentAdapter struct{ fakeAdapter }

func (silentAdapter) Stream(ctx context.Context, _ *provider.NormalizedModelRequest) (<-chan provider.StreamChunk, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// slowAdapter answers after a while.
type slowAdapter struct {
	fakeAdapter
	after time.Duration
}

func (s slowAdapter) Stream(ctx context.Context, _ *provider.NormalizedModelRequest) (<-chan provider.StreamChunk, error) {
	out := make(chan provider.StreamChunk)
	go func() {
		defer close(out)
		for _, c := range []provider.StreamChunk{{Data: []byte(`{"id":"slow"}`)}, {Done: true}} {
			select {
			case <-time.After(s.after):
				out <- c
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func streamThrough(ctx context.Context, tr *health.Tracker, cs ...streamCandidate) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
	streamWithFallback(rec, req, cs, &provider.NormalizedModelRequest{Model: "auto"}, nil, tr, nil, "req", attemptMeta{})
	return rec
}

func TestOrderedStreamLeavesASilentProvider(t *testing.T) {
	rec := streamThrough(context.Background(), health.New(),
		streamCandidate{adapter: silentAdapter{}, modelID: "hung", providerID: "hung", patience: 20 * time.Millisecond},
		streamCandidate{adapter: slowAdapter{after: time.Millisecond}, modelID: "next", providerID: "next", patience: -1})
	if rec.Code != 200 || rec.Header().Get("X-Router-Selected-Model") != "next" {
		t.Fatalf("%d from %q: %s", rec.Code, rec.Header().Get("X-Router-Selected-Model"), rec.Body)
	}
}

func TestLastInTheOrderIsWaitedFor(t *testing.T) {
	old := firstTokenTimeout
	firstTokenTimeout = 5 * time.Millisecond
	t.Cleanup(func() { firstTokenTimeout = old })
	c := streamCandidate{adapter: slowAdapter{after: 50 * time.Millisecond}, modelID: "slow", providerID: "slow"}
	if rec := streamThrough(context.Background(), health.New(), c); rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("without the order: %d, want the usual first-token timeout", rec.Code)
	}
	c.patience = -1
	if rec := streamThrough(context.Background(), health.New(), c); rec.Code != 200 {
		t.Fatalf("last in the order: %d %s", rec.Code, rec.Body)
	}
}

// A prompt that is too long comes back as a 400 whatever the others said, so
// the agent can shorten it, and it does not count against the provider.
func TestARejectedRequestReachesTheClientAndSparesTheProvider(t *testing.T) {
	bad := &fakeStreamingAdapter{streamErr: fmt.Errorf("%w: provider status 400", provider.ErrProviderBadReq)}
	down := &fakeStreamingAdapter{streamErr: fmt.Errorf("%w: provider status 503", provider.ErrProvider5xx)}
	tr := health.New()
	for i := 0; i < 6; i++ {
		rec := streamThrough(context.Background(), tr,
			streamCandidate{adapter: bad, modelID: "short", providerID: "short"},
			streamCandidate{adapter: down, modelID: "down", providerID: "down"})
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "provider_bad_request") {
			t.Fatalf("%d %s, want the 400", rec.Code, rec.Body)
		}
	}
	if tr.CircuitOpen("short") || !tr.CircuitOpen("down") {
		t.Errorf("circuits: short open=%v, down open=%v", tr.CircuitOpen("short"), tr.CircuitOpen("down"))
	}
}

// A client that hangs up is nobody's failure, and nobody else is asked.
func TestAHungUpClientIsNotAProviderFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	next := &fakeStreamingAdapter{}
	tr := health.NewWithConfig(1, time.Minute)
	streamThrough(ctx, tr,
		streamCandidate{adapter: silentAdapter{}, modelID: "a", providerID: "a", patience: time.Minute},
		streamCandidate{adapter: next, modelID: "b", providerID: "b", patience: -1})
	if next.streamCalls != 0 || tr.CircuitOpen("a") {
		t.Errorf("next asked %d times, a blamed: %v", next.streamCalls, tr.CircuitOpen("a"))
	}
}
