package provider

import (
	"errors"
	"strings"
	"testing"
)

func TestTooLongPromptIsRecognised(t *testing.T) {
	const quoted = "secret from the prompt"
	for name, c := range map[string]struct {
		status      int
		body, limit string
		tooLong     bool
	}{
		"vllm, code as a number": {400, `{"error":{"message":"This model's maximum context length is 131072 tokens. However, you requested 200000 tokens. ` + quoted + `","type":"BadRequestError","code":400}}`, "131072", true},
		"openai":                 {400, `{"error":{"message":"` + quoted + `","code":"context_length_exceeded"}}`, "", true},
		"litellm":                {400, `{"error":{"message":"litellm.ContextWindowExceededError: ` + quoted + `","code":"400"}}`, "", true},
		"anthropic":              {400, `{"type":"error","error":{"message":"prompt is too long: 212000 tokens > 200000 maximum"}}`, "200000", true},
		"not json, 413":          {413, `prompt is too long`, "", true},
		"another 400":            {400, `{"error":{"message":"unknown field context"}}`, "", false},
		"an outage":              {503, `{"error":{"message":"maximum context length is 131072 tokens"}}`, "", false},
	} {
		err := mapOpenAIStatus(c.status, strings.NewReader(c.body))
		if errors.Is(err, ErrContextTooLong) != c.tooLong {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if c.tooLong && !errors.Is(err, ErrProviderBadReq) {
			t.Errorf("%s: must still count as a rejected request", name)
		}
		if strings.Contains(err.Error(), quoted) {
			t.Errorf("%s: the provider's text got through: %v", name, err)
		}
		if c.limit != "" && !strings.HasSuffix(err.Error(), "maximum context length is "+c.limit+" tokens") {
			t.Errorf("%s: %v, want the limit %s", name, err, c.limit)
		}
	}
}
