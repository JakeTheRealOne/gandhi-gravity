package vault

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type authStyle int

const (
	authUnsupported authStyle = iota
	authBearer
	authAnthropic
	authGoogAPIKey
	authAzureAPIKey
)

type providerSpec struct {
	defaultBaseURL string
	probePath      string
	auth           authStyle
	defaultHeaders map[string]string
}

var providerSpecs = map[string]providerSpec{
	"openrouter":        {defaultBaseURL: "https://openrouter.ai/api/v1", probePath: "/models", auth: authBearer},
	"anthropic":         {defaultBaseURL: "https://api.anthropic.com/v1", probePath: "/models", auth: authAnthropic, defaultHeaders: map[string]string{"anthropic-version": "2023-06-01"}},
	"openai":            {defaultBaseURL: "https://api.openai.com/v1", probePath: "/models", auth: authBearer},
	"google-genai":      {defaultBaseURL: "https://generativelanguage.googleapis.com/v1beta", probePath: "/models", auth: authGoogAPIKey},
	"azure-foundry":     {probePath: "/models", auth: authAzureAPIKey},
	"openai-compatible": {probePath: "/models", auth: authBearer},
	"vertex-ai":         {auth: authUnsupported},
	"aws-bedrock":       {auth: authUnsupported},
	"litert-lm":         {auth: authUnsupported},

	// OpenAI-compatible vendor presets (and local runtimes).
	"deepseek":  {defaultBaseURL: "https://api.deepseek.com/v1", probePath: "/models", auth: authBearer},
	"groq":      {defaultBaseURL: "https://api.groq.com/openai/v1", probePath: "/models", auth: authBearer},
	"mistral":   {defaultBaseURL: "https://api.mistral.ai/v1", probePath: "/models", auth: authBearer},
	"together":  {defaultBaseURL: "https://api.together.xyz/v1", probePath: "/models", auth: authBearer},
	"fireworks": {defaultBaseURL: "https://api.fireworks.ai/inference/v1", probePath: "/models", auth: authBearer},
	"xai":       {defaultBaseURL: "https://api.x.ai/v1", probePath: "/models", auth: authBearer},
	"ollama":    {defaultBaseURL: "http://127.0.0.1:11434/v1", probePath: "/models", auth: authBearer},
	"lmstudio":  {defaultBaseURL: "http://127.0.0.1:1234/v1", probePath: "/models", auth: authBearer},
	"vllm":      {defaultBaseURL: "http://127.0.0.1:8000/v1", probePath: "/models", auth: authBearer},
}

func knownProviders() []string {
	names := make([]string, 0, len(providerSpecs))
	for name := range providerSpecs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// KnownProviders returns the sorted provider identifiers accepted by the vault.
func KnownProviders() []string { return knownProviders() }

func (v *Vault) testEntry(ctx context.Context, e entry) TestResult {
	res := TestResult{KeyID: e.KeyID, Provider: e.Provider, Status: "error"}
	spec, ok := providerSpecs[e.Provider]
	if !ok {
		res.Error = fmt.Sprintf("unknown provider %q", e.Provider)
		return res
	}
	if spec.auth == authUnsupported || spec.probePath == "" {
		res.Error = fmt.Sprintf("connectivity test is not supported yet for provider %q", e.Provider)
		return res
	}
	endpoint := strings.TrimRight(e.BaseURL, "/") + spec.probePath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		res.Error = "invalid provider endpoint"
		return res
	}
	for k, val := range spec.defaultHeaders {
		req.Header.Set(k, val)
	}
	for k, val := range e.CustomHeaders {
		req.Header.Set(k, val)
	}
	switch spec.auth {
	case authBearer:
		req.Header.Set("Authorization", "Bearer "+e.Secret)
	case authAnthropic:
		req.Header.Set("x-api-key", e.Secret)
	case authGoogAPIKey:
		req.Header.Set("x-goog-api-key", e.Secret)
	case authAzureAPIKey:
		req.Header.Set("api-key", e.Secret)
	}
	start := time.Now()
	resp, err := v.httpClient.Do(req)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = sanitizeRequestError(err)
		return res
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	res.HTTPStatus = resp.StatusCode
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		res.Status = "valid"
		res.OK = true
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		res.Status = "invalid"
		res.Error = fmt.Sprintf("provider rejected key (HTTP %d)", resp.StatusCode)
	default:
		res.Status = "error"
		res.Error = fmt.Sprintf("provider returned HTTP %d", resp.StatusCode)
	}
	return res
}

// sanitizeRequestError keeps network errors without echoing query strings
// that could contain credentials.
func sanitizeRequestError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, parseErr := url.Parse(ue.URL); parseErr == nil {
			u.RawQuery = ""
			u.User = nil
			return fmt.Sprintf("%s %s: %v", ue.Op, u.String(), ue.Err)
		}
		return ue.Err.Error()
	}
	return err.Error()
}
