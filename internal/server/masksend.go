package server

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/magnusfroste/sluss/internal/audit"
	"github.com/magnusfroste/sluss/internal/council"
	"github.com/magnusfroste/sluss/internal/engine"
	"github.com/magnusfroste/sluss/internal/masking"
	"github.com/magnusfroste/sluss/internal/openai"
	"github.com/magnusfroste/sluss/internal/provider"
	"github.com/magnusfroste/sluss/internal/router"
)

// ActionRequestMasked records that a question was sent with placeholders in
// place of personal identifiers or secrets (ISSUE-151). Types and counts only.
const ActionRequestMasked = audit.Action("request.masked")

var maskedTotal = promauto.NewCounter(prometheus.CounterOpts{
	Name: "router_masked_requests_total",
	Help: "Questions sent to a cloud model with personal identifiers or secrets replaced by placeholders (ISSUE-151).",
})

// maskSend is "mask and send" (ISSUE-151) for one request. The choice is made
// for each attempt, not once for the request: the chain may start with a local
// model, which gets the question as it is, and go on to a cloud model, which
// must only ever get placeholders. A nil maskSend masks nothing. The values
// stay in this request's memory. Not safe for concurrent use.
type maskSend struct {
	o   *ChatOptions
	w   http.ResponseWriter
	r   *http.Request
	job *router.JobDescriptor

	original []openai.Message
	masked   []openai.Message // with the instruction first; set by values
	masker   *masking.Masker
	sentTo   map[string]bool // cloud models that were sent placeholders
}

// newMaskSend returns nil when no matched rule asks for "mask and send".
func (o *ChatOptions) newMaskSend(w http.ResponseWriter, r *http.Request, job *router.JobDescriptor, dec engine.RouteDecision, normalized *provider.NormalizedModelRequest) *maskSend {
	if !dec.Mask || normalized == nil {
		return nil
	}
	return &maskSend{o: o, w: w, r: r, job: job, original: normalized.Messages, sentTo: map[string]bool{}}
}

// values masks the conversation the first time it is needed and reports
// whether there was anything to mask.
func (m *maskSend) values() bool {
	if m.masker == nil {
		m.masker = masking.New()
		out := m.masker.Messages(m.original)
		m.masked = append([]openai.Message{{Role: "system", Content: masking.Instruction}}, out...)
	}
	return m.masker.Masked()
}

// needed reports whether modelID must get placeholders: it is not local, and
// the conversation holds something to mask.
func (m *maskSend) needed(modelID string) bool {
	return m != nil && m.o.egressForModel(modelID) != "local" && m.values()
}

// sending records that placeholders are about to go to target: the header, the
// log and one audit entry per model. It returns the masker that restores the
// answer. Call it only when something is masked.
func (m *maskSend) sending(target string) *masking.Masker {
	if m.sentTo[target] {
		return m.masker
	}
	if len(m.sentTo) == 0 {
		maskedTotal.Inc()
	}
	m.sentTo[target] = true
	summary := m.masker.Summary()
	m.w.Header().Set("X-Router-Masked", summary)
	if m.o.Logger != nil {
		m.o.Logger.InfoContext(m.r.Context(), "mask and send: values replaced before the cloud model",
			"request_id", m.job.RequestID, "model", target, "masked", summary)
	}
	audit.Record(m.r.Context(), m.o.Auditor, audit.Entry{
		Action:    ActionRequestMasked,
		Actor:     AdminUserFromContext(m.r.Context()),
		TenantID:  m.job.TenantID,
		ProjectID: m.job.ProjectID,
		RequestID: m.job.RequestID,
		Target:    target,
		Outcome:   "masked",
		Reason:    "personal identifiers and secrets replaced with placeholders before a cloud model",
		Detail:    map[string]string{"masked": summary},
	})
	return m.masker
}

// apply prepares req, one attempt's own copy of the request, for modelID. It
// returns the masker that restores the answer, nil when the model gets the
// question as it is.
func (m *maskSend) apply(req *provider.NormalizedModelRequest, modelID string) *masking.Masker {
	if !m.needed(modelID) {
		return nil
	}
	req.Messages = m.masked
	return m.sending(modelID)
}

// applyDefault is apply for the default provider, used when no adapter is
// registered for the chosen one. Where it runs is not known, so it counts as
// not local.
func (m *maskSend) applyDefault(req *provider.NormalizedModelRequest, providerName string) *masking.Masker {
	if m == nil || !m.values() {
		return nil
	}
	req.Messages = m.masked
	return m.sending(providerName)
}

// neededByAny reports whether any member of a council panel must get
// placeholders.
func (m *maskSend) neededByAny(panel []council.Candidate) bool {
	for _, c := range panel {
		if m.needed(c.ModelID) {
			return true
		}
	}
	return false
}

// maskReason says, for the dry-run, what "mask and send" would do with these
// messages: types and counts only. Empty when there is nothing to say.
func (o *ChatOptions) maskReason(dec engine.RouteDecision, messages []openai.Message) string {
	if !dec.Mask {
		return ""
	}
	masker := masking.New()
	_ = masker.Messages(messages)
	summary := masker.Summary()
	if o.egressForModel(dec.SelectedModel) != "local" {
		if summary == "" {
			return ""
		}
		return "mask and send: " + summary + " replaced with placeholders before the cloud model, restored in the answer"
	}
	reason := "mask and send: the answering model is local, so nothing is masked"
	if summary == "" {
		return reason
	}
	for _, fb := range dec.Fallbacks {
		if o.egressForModel(fb.ModelID) != "local" {
			return reason + "; if it fails, " + summary + " replaced with placeholders before the cloud model " + fb.ModelID + " is tried"
		}
	}
	return reason
}
