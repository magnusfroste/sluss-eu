package server

import (
	"strings"
	"testing"

	"github.com/magnusfroste/sluss/internal/provider"
)

// The operator's own order (engine SetAutoOrder) is a chain like any other:
// the local model gets the question as it is, the cloud model after it does not.
func TestMaskSendInTheOperatorsOrder(t *testing.T) {
	bothWays(t, func(t *testing.T, stream bool) {
		s := newMaskSetup(t, "far", nil, nil) // scoring alone would pick far
		s.engine.SetAutoOrder([]string{"own", "far"})
		s.own.err = provider.ErrProvider5xx
		rec := postChat(t, s.h, askMask(stream))
		if got := maskAnswer(t, rec, stream); got != "Sent to "+maskMail+"." {
			t.Errorf("answer = %q", got)
		}
		if len(s.own.got) != 1 || !strings.Contains(s.own.got[0], maskMail) {
			t.Errorf("the local model got %v, want the question as it is", s.own.got)
		}
		if len(s.far.got) != 1 || strings.Contains(s.far.got[0], maskMail) {
			t.Errorf("the cloud model got %v, want placeholders", s.far.got)
		}
		if rec.Header().Get("X-Router-Masked") != "email:1" || s.masked() != "far" {
			t.Errorf("header %q, audit %q", rec.Header().Get("X-Router-Masked"), s.masked())
		}
	})
}
