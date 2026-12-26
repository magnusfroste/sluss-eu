package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/magnusfroste/sluss/internal/audit"
	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/openai"
	"github.com/magnusfroste/sluss/internal/provider"
	"github.com/magnusfroste/sluss/internal/registry"
	"github.com/magnusfroste/sluss/internal/router"
)

// sayAdapter answers with a fixed text, or fails.
type sayAdapter struct {
	name, text string
	err        error
}

func (a *sayAdapter) Name() string { return a.name }

func (a *sayAdapter) Complete(context.Context, *provider.NormalizedModelRequest) (*openai.ChatResponse, error) {
	if a.err != nil {
		return nil, a.err
	}
	return &openai.ChatResponse{Model: a.name,
		Choices: []openai.Choice{{Message: openai.Message{Role: "assistant", Content: a.text}}}}, nil
}

func (a *sayAdapter) Stream(context.Context, *provider.NormalizedModelRequest) (<-chan provider.StreamChunk, error) {
	if a.err != nil {
		return nil, a.err
	}
	data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": a.text}}}})
	out := make(chan provider.StreamChunk, 2)
	out <- provider.StreamChunk{Data: data}
	out <- provider.StreamChunk{Done: true}
	close(out)
	return out, nil
}

// answeredBySetup has a local model "own", tagged local, and "far", without
// tags unless farTags are given, tried in the given order.
func answeredBySetup(t *testing.T, farTags []string, order []string, tune func(*ChatOptions)) (http.Handler, *sayAdapter, *sayAdapter, *audit.MemorySink) {
	t.Helper()
	def := registry.DefaultDefinition()
	base := def.Models[2] // premium, so it is allowed for any risk
	add := func(id string, tags []string) registry.Model {
		m := base
		m.ID, m.ProviderID, m.ProviderModelID, m.ComplianceTags = id, id+"-conn", id+"-wire", tags
		return m
	}
	conn := func(id string) registry.Provider {
		p := def.Providers[0]
		p.ID, p.Name = id, id
		return p
	}
	def.Providers = []registry.Provider{conn("own-conn"), conn("far-conn")}
	def.Models = []registry.Model{add("own", []string{"local"}), add("far", farTags)}
	snap, err := registry.NewSnapshot(def)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	store, err := registry.NewStore(snap)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	eng := engine.New(store)
	eng.SetAutoOrder(order)
	own, far, sink := &sayAdapter{name: "own", text: "hi"}, &sayAdapter{name: "far", text: "hi"}, audit.NewMemorySink(0)
	opts := ChatOptions{Engine: eng, Auditor: sink, Adapters: map[string]provider.Adapter{"own-conn": own, "far-conn": far}}
	if tune != nil {
		tune(&opts)
	}
	return ChatCompletionsHandler(&sayAdapter{name: "default", text: "hi"}, opts), own, far, sink
}

func wantHeaders(t *testing.T, h http.Header, model, conn, tags, egress string) {
	t.Helper()
	for name, want := range map[string]string{"X-Router-Selected-Model": model, "X-Router-Selected-Provider": conn,
		"X-Router-Selected-Tags": tags, "X-Router-Egress": egress} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// The headers name the model that answered, and "local" is only said when no
// other kind of model was sent the question.
func TestHeadersSayWhoAnsweredAndWhereTheQuestionWent(t *testing.T) {
	down := provider.ErrProvider5xx
	localFirst, cloudFirst := []string{"own", "far"}, []string{"far", "own"}
	for _, c := range []struct {
		name           string
		order, farTags []string
		ownErr, farErr error
		model, tags    string
		egress         string
	}{
		{name: "local answers", order: localFirst, model: "own", tags: "local", egress: "local"},
		{name: "local fails, cloud answers", order: localFirst, ownErr: down, model: "far", egress: "cloud"},
		{name: "cloud fails, local answers", order: cloudFirst, farErr: down, model: "own", tags: "local", egress: "cloud"},
		{name: "local fails, another local answers", order: localFirst, farTags: []string{"on-prem"}, ownErr: down, model: "far", tags: "on-prem", egress: "local"},
	} {
		for way, stream := range map[string]bool{"complete": false, "stream": true} {
			t.Run(c.name+"/"+way, func(t *testing.T) {
				h, own, far, _ := answeredBySetup(t, c.farTags, c.order, nil)
				own.err, far.err = c.ownErr, c.farErr
				rec := postChat(t, h, openai.ChatRequest{Model: "auto", Stream: stream, Messages: []openai.Message{{Role: "user", Content: "hello"}}})
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d: %s", rec.Code, rec.Body)
				}
				wantHeaders(t, rec.Header(), c.model, c.model+"-conn", c.tags, c.egress)
			})
		}
	}
}

// Every council member is sent the question, so one cloud member is enough.
func TestHeadersAfterACouncil(t *testing.T) {
	req := openai.ChatRequest{Model: "auto", Messages: []openai.Message{{Role: "user", Content: "hello"}}}
	task := string(router.NewJobDescriptor(router.JobDescriptorInput{Request: &req}).TaskType)
	council := func(o *ChatOptions) { o.CouncilTasks = map[string]bool{task: true} }
	for _, c := range []struct {
		name    string
		ownErr  error
		farTags []string
		model   string
		tags    string
		egress  string
	}{
		{name: "the cloud member wins", ownErr: provider.ErrProvider5xx, model: "far", egress: "cloud"},
		{name: "the local member wins", model: "own", tags: "local", egress: "cloud"},
		{name: "all local", farTags: []string{"local"}, model: "own", tags: "local", egress: "local"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, own, _, _ := answeredBySetup(t, c.farTags, []string{"own", "far"}, council)
			own.err = c.ownErr
			rec := postChat(t, h, req)
			if rec.Header().Get("X-Router-Council") != "true" {
				t.Fatalf("no council: %d %s", rec.Code, rec.Body)
			}
			wantHeaders(t, rec.Header(), c.model, c.model+"-conn", c.tags, c.egress)
		})
	}
}

// Nothing is known about where the default provider runs, so nothing is said.
func TestHeadersFromTheDefaultProvider(t *testing.T) {
	h, _, _, _ := answeredBySetup(t, nil, []string{"own"}, func(o *ChatOptions) {
		o.Adapters = map[string]provider.Adapter{"other": &sayAdapter{name: "other"}}
	})
	rec := postChat(t, h, openai.ChatRequest{Model: "auto", Messages: []openai.Message{{Role: "user", Content: "hello"}}})
	wantHeaders(t, rec.Header(), "default", "default", "", "")
}

// A flagged answer is recorded against the model that gave it.
func TestFlaggedAnswerNamesTheModelThatAnswered(t *testing.T) {
	for way, stream := range map[string]bool{"complete": false, "stream": true} {
		t.Run(way, func(t *testing.T) {
			h, own, far, sink := answeredBySetup(t, nil, []string{"own", "far"}, nil)
			own.err, far.text = provider.ErrProvider5xx, "Write to anna.svensson@example.com"
			postChat(t, h, openai.ChatRequest{Model: "auto", Stream: stream, Messages: []openai.Message{{Role: "user", Content: "hello"}}})
			var got []string
			for _, e := range sink.Entries() {
				if e.Action == ActionAnswerFlagged {
					got = append(got, e.Target)
				}
			}
			if len(got) != 1 || got[0] != "far" {
				t.Errorf("response.flagged for %v, want far", got)
			}
		})
	}
}
