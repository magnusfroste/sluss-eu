package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/magnusfroste/sluss/internal/audit"
	"github.com/magnusfroste/sluss/internal/contextproc"
	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/openai"
	"github.com/magnusfroste/sluss/internal/policy"
	"github.com/magnusfroste/sluss/internal/provider"
	"github.com/magnusfroste/sluss/internal/registry"
	"github.com/magnusfroste/sluss/internal/router"
)

const (
	maskMail     = "anna.svensson@example.com"
	maskQuestion = "Write a short friendly reply to " + maskMail
)

// echoAdapter keeps what it was sent and answers with the address it saw: the
// real one, or the placeholder, which a stream splits between two chunks.
type echoAdapter struct {
	name string
	err  error
	got  []string // the messages of each request, as JSON
}

func (a *echoAdapter) Name() string { return a.name }

func (a *echoAdapter) see(req *provider.NormalizedModelRequest) string {
	b, _ := json.Marshal(req.Messages)
	a.got = append(a.got, string(b))
	if strings.Contains(string(b), "[EMAIL_1]") {
		return "[EMAIL_1]"
	}
	return maskMail
}

func (a *echoAdapter) Complete(_ context.Context, req *provider.NormalizedModelRequest) (*openai.ChatResponse, error) {
	saw := a.see(req)
	if a.err != nil {
		return nil, a.err
	}
	return &openai.ChatResponse{Model: a.name,
		Choices: []openai.Choice{{Message: openai.Message{Role: "assistant", Content: "Sent to " + saw + "."}}}}, nil
}

func (a *echoAdapter) Stream(_ context.Context, req *provider.NormalizedModelRequest) (<-chan provider.StreamChunk, error) {
	saw := a.see(req)
	if a.err != nil {
		return nil, a.err
	}
	out := make(chan provider.StreamChunk, 3)
	out <- provider.StreamChunk{Data: restChunk("Sent to " + saw[:4])}
	out <- provider.StreamChunk{Data: restChunk(saw[4:] + ".")}
	out <- provider.StreamChunk{Done: true}
	close(out)
	return out, nil
}

// maskSetup is a chat handler over one local and one cloud model, "own" and
// "far", under a rule that masks personal data. The one named first has the
// higher quality, so the engine picks it and falls back to the other.
type maskSetup struct {
	h        http.Handler
	engine   *engine.Engine
	policies *policy.Cache
	audit    *audit.MemorySink
	own, far *echoAdapter
}

func newMaskSetup(t *testing.T, first string, farTags []string, tune func(*ChatOptions)) *maskSetup {
	t.Helper()
	def := registry.DefaultDefinition()
	base := def.Models[2] // premium, so it is allowed for any risk
	model := func(id string, tags []string) registry.Model {
		m := base
		m.ID, m.ProviderID, m.ProviderModelID, m.ComplianceTags = id, id, id+"-wire", tags
		m.QualityScores = map[string]float64{}
		q := 0.3
		if id == first {
			q = 0.99
		}
		for _, task := range []router.TaskType{router.TaskSimpleChat, router.TaskSummarization, router.TaskCreativeCopy, router.TaskUnknownHighRisk} {
			m.QualityScores[string(task)] = q
		}
		return m
	}
	prov := func(id string) registry.Provider {
		p := def.Providers[0]
		p.ID, p.Name = id, id
		return p
	}
	def.Providers = []registry.Provider{prov("own"), prov("far")}
	def.Models = []registry.Model{model("own", []string{"local"}), model("far", farTags)}
	snap, err := registry.NewSnapshot(def)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	store, err := registry.NewStore(snap)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	doc, err := policy.Parse([]byte(`version: pv_mask
metadata: {owner: t, description: t}
settings: {default_model_profile: balanced, conservative_unknowns: true, max_router_overhead_ms: 100, default_timeout_ms: 30000, default_retention: standard}
rules:
  - id: pii_mask
    when: {sensitivity: pii}
    route: {mask: true, force: {context_pipeline: true}}
  - id: default
    when: {}
    route: {defaults: {model_profile: balanced}}
`))
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	policies, err := policy.NewCache([]policy.Source{{Policy: doc, Registry: snap}})
	if err != nil {
		t.Fatalf("policy cache: %v", err)
	}
	s := &maskSetup{engine: engine.New(store), policies: policies, audit: audit.NewMemorySink(0), own: &echoAdapter{name: "own"}, far: &echoAdapter{name: "far"}}
	opts := ChatOptions{
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Engine:      s.engine,
		Adapters:    map[string]provider.Adapter{"own": s.own, "far": s.far},
		PolicyCache: s.policies,
		Auditor:     s.audit,
	}
	if tune != nil {
		tune(&opts)
	}
	s.h = ChatCompletionsHandler(s.far, opts)
	return s
}

// masked is the models named in the request.masked audit entries.
func (s *maskSetup) masked() string {
	var to []string
	for _, e := range s.audit.Entries() {
		if e.Action == ActionRequestMasked {
			to = append(to, e.Target)
		}
	}
	return strings.Join(to, ",")
}

// maskAnswer is the text the client got, from JSON or from a stream.
func maskAnswer(t *testing.T, rec *httptest.ResponseRecorder, stream bool) string {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if !stream {
		var resp openai.ChatResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return answerText(&resp)
	}
	var b strings.Builder
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		var c struct {
			Choices []struct{ Delta struct{ Content string } }
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &c) == nil && len(c.Choices) > 0 {
			b.WriteString(c.Choices[0].Delta.Content)
		}
	}
	return b.String()
}

func bothWays(t *testing.T, f func(t *testing.T, stream bool)) {
	t.Run("complete", func(t *testing.T) { f(t, false) })
	t.Run("stream", func(t *testing.T) { f(t, true) })
}

func askMask(stream bool, msgs ...openai.Message) openai.ChatRequest {
	if len(msgs) == 0 {
		msgs = []openai.Message{{Role: "user", Content: maskQuestion}}
	}
	return openai.ChatRequest{Model: "auto", Stream: stream, Messages: msgs}
}

func TestMaskSendPerAttempt(t *testing.T) {
	down := provider.ErrProvider5xx
	cases := []struct {
		name             string
		first            string
		farTags          []string
		ownErr, farErr   error
		answeredBy       string
		ownCalls, farGot int
		masked           string // audit targets; the header is set when not empty
	}{
		{name: "local first, cloud answers", first: "own", ownErr: down, answeredBy: "far", ownCalls: 1, farGot: 1, masked: "far"},
		{name: "local first, local answers", first: "own", answeredBy: "own", ownCalls: 1},
		{name: "cloud first, cloud answers", first: "far", answeredBy: "far", farGot: 1, masked: "far"},
		{name: "cloud first, local answers", first: "far", farErr: down, answeredBy: "own", ownCalls: 1, farGot: 1, masked: "far"},
		{name: "all local", first: "own", farTags: []string{"on-prem"}, ownErr: down, answeredBy: "far", ownCalls: 1, farGot: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bothWays(t, func(t *testing.T, stream bool) {
				s := newMaskSetup(t, c.first, c.farTags, nil)
				s.own.err, s.far.err = c.ownErr, c.farErr
				// The address stands in a tool call too: masking one attempt
				// must not change what the next one is sent.
				rec := postChat(t, s.h, askMask(stream,
					openai.Message{Role: "assistant", ToolCalls: []any{map[string]any{"id": "c1", "type": "function",
						"function": map[string]any{"name": "lookup", "arguments": `{"mail":"` + maskMail + `"}`}}}},
					openai.Message{Role: "tool", ToolCallID: "c1", Content: "found"},
					openai.Message{Role: "user", Content: maskQuestion}))

				if got := maskAnswer(t, rec, stream); got != "Sent to "+maskMail+"." {
					t.Errorf("answer = %q, want the address put back", got)
				}
				if got := rec.Header().Get("X-Router-Selected-Model"); got != c.answeredBy {
					t.Errorf("answered by %q, want %q", got, c.answeredBy)
				}
				if len(s.own.got) != c.ownCalls || len(s.far.got) != c.farGot {
					t.Fatalf("calls: own %d, far %d; want %d, %d", len(s.own.got), len(s.far.got), c.ownCalls, c.farGot)
				}
				for _, q := range s.own.got {
					if strings.Contains(q, "[EMAIL_1]") || strings.Count(q, maskMail) != 2 {
						t.Errorf("a local model must get the question as it is, got %s", q)
					}
				}
				for _, q := range s.far.got {
					if isMasked := !strings.Contains(q, maskMail) && strings.Contains(q, "[EMAIL_1]"); isMasked != (c.masked != "") {
						t.Errorf("masked = %v, want %v: %s", isMasked, c.masked != "", q)
					}
				}
				wantHeader := ""
				if c.masked != "" {
					wantHeader = "email:1"
				}
				if got := rec.Header().Get("X-Router-Masked"); got != wantHeader {
					t.Errorf("X-Router-Masked = %q, want %q", got, wantHeader)
				}
				if got := s.masked(); got != c.masked {
					t.Errorf("request.masked for %q, want %q", got, c.masked)
				}
			})
		})
	}
}

// A chosen provider without an adapter hands the request to the default
// provider, which is not known to be local.
func TestMaskSendDefaultProvider(t *testing.T) {
	bothWays(t, func(t *testing.T, stream bool) {
		s := newMaskSetup(t, "own", nil, func(o *ChatOptions) {
			o.Adapters = map[string]provider.Adapter{"other": &echoAdapter{name: "other"}}
		})
		rec := postChat(t, s.h, askMask(stream))
		if got := maskAnswer(t, rec, stream); got != "Sent to "+maskMail+"." {
			t.Errorf("answer = %q", got)
		}
		if len(s.far.got) != 1 || strings.Contains(s.far.got[0], maskMail) {
			t.Errorf("the default provider got %v", s.far.got)
		}
		if rec.Header().Get("X-Router-Masked") != "email:1" || s.masked() != "far" {
			t.Errorf("header %q, audit %q", rec.Header().Get("X-Router-Masked"), s.masked())
		}
	})
}

// The council sends one request to all its members at once, so it is only for
// a question that no member needs masked.
func TestMaskSendCouncil(t *testing.T) {
	for _, c := range []struct {
		name    string
		farTags []string
		council string
	}{{"a cloud member", nil, ""}, {"all local", []string{"local"}, "true"}} {
		t.Run(c.name, func(t *testing.T) {
			task := string(router.NewJobDescriptor(router.JobDescriptorInput{Request: ptrTo(askMask(false))}).TaskType)
			s := newMaskSetup(t, "own", c.farTags, func(o *ChatOptions) { o.CouncilTasks = map[string]bool{task: true} })
			rec := postChat(t, s.h, askMask(false))
			if got := rec.Header().Get("X-Router-Council"); got != c.council {
				t.Errorf("council = %q, want %q", got, c.council)
			}
			if c.council == "" && len(s.far.got) != 0 {
				t.Errorf("the cloud member got %v", s.far.got)
			}
			if rec.Header().Get("X-Router-Masked") != "" || s.masked() != "" {
				t.Error("nothing was masked, so nothing may say so")
			}
		})
	}
}

func ptrTo[T any](v T) *T { return &v }

// spyProcessor keeps what the context pipeline was given.
type spyProcessor struct{ got []string }

func (*spyProcessor) Name() string { return "spy" }
func (p *spyProcessor) Process(_ context.Context, req *provider.NormalizedModelRequest, _ *router.JobDescriptor) (contextproc.Result, error) {
	b, _ := json.Marshal(req.Messages)
	p.got = append(p.got, string(b))
	return contextproc.Result{}, nil
}

// The context pipeline sees what the model will see, once for each version.
func TestMaskSendContextPipeline(t *testing.T) {
	spy := &spyProcessor{}
	s := newMaskSetup(t, "own", nil, func(o *ChatOptions) {
		o.ContextPipelineEnabled = true
		o.ContextPipeline = &contextproc.Pipeline{Processors: []contextproc.Processor{spy},
			TotalTimeout: time.Minute, PerProcessorSoft: time.Minute, PerProcessorHard: time.Minute}
	})
	s.own.err = provider.ErrProvider5xx
	maskAnswer(t, postChat(t, s.h, askMask(false)), false)
	if len(spy.got) != 2 || !strings.Contains(spy.got[0], maskMail) || strings.Contains(spy.got[1], maskMail) {
		t.Errorf("the pipeline saw %q, want the original and then the masked question", spy.got)
	}
}

// The dry-run says what a request would get.
func TestMaskSendDryRun(t *testing.T) {
	for _, c := range []struct {
		name, first string
		farTags     []string
		want        string
	}{
		{"cloud first", "far", nil, "mask and send: email:1 replaced with placeholders before the cloud model, restored in the answer"},
		{"local first, cloud after", "own", nil, "mask and send: the answering model is local, so nothing is masked; if it fails, email:1 replaced with placeholders before the cloud model far is tried"},
		{"all local", "own", []string{"local"}, "mask and send: the answering model is local, so nothing is masked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newMaskSetup(t, c.first, c.farTags, nil)
			dec, _, err := explainRoute(s.engine, s.policies, nil, explainInput{Request: ptrTo(askMask(false))})
			if err != nil {
				t.Fatal(err)
			}
			if got := dec.DecisionReasons[len(dec.DecisionReasons)-1]; got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}
