package vault

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestChatOpenAICompatible(t *testing.T) {
	var gotPath, gotAuth, gotTitle string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotTitle = r.Header.Get("X-Title")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"choices":[{"message":{"content":"hello back","reasoning":"thought"},"finish_reason":"stop"}],
			"usage":{
				"prompt_tokens":120,
				"completion_tokens":30,
				"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":5},
				"completion_tokens_details":{"reasoning_tokens":7},
				"cost":0.0012
			}
		}`)
	}))
	defer srv.Close()

	v := newPassphraseVault(t, t.TempDir())
	secret := "sk-openrouter-secret-123456"
	key, err := v.AddKey(AddKeyInput{
		Provider:      "openrouter",
		Secret:        secret,
		BaseURL:       srv.URL,
		CustomHeaders: map[string]string{"X-Title": "test-title"},
	})
	if err != nil {
		t.Fatal(err)
	}
	temp, topP := 0.3, 0.9
	resp, err := v.Chat(context.Background(), key.KeyID, ChatRequest{
		Model:           "anthropic/claude-sonnet-5.5",
		Messages:        []ChatMessage{{Role: "system", Content: "be brief"}, {Role: "user", Content: "hi"}},
		MaxOutputTokens: 128,
		Temperature:     &temp,
		TopP:            &topP,
		StopSequences:   []string{"END"},
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Text != "hello back" || resp.Reasoning != "thought" || resp.StopReason != "stop" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	want := Usage{InputTokens: 95, OutputTokens: 30, ReasoningTokens: 7, CacheReadTokens: 20, CacheWriteTokens: 5}
	if resp.Usage != want {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, want)
	}
	if resp.ReportedCostUSD == nil || *resp.ReportedCostUSD != 0.0012 {
		t.Fatalf("reported cost = %v", resp.ReportedCostUSD)
	}
	if gotPath != "/chat/completions" || gotAuth != "Bearer "+secret || gotTitle != "test-title" {
		t.Fatalf("unexpected request path=%q auth=%q title=%q", gotPath, gotAuth, gotTitle)
	}
	if gotBody["model"] != "anthropic/claude-sonnet-5.5" || gotBody["max_tokens"] != float64(128) ||
		gotBody["temperature"] != 0.3 || gotBody["top_p"] != 0.9 || gotBody["reasoning_effort"] != "high" {
		t.Fatalf("unexpected request body: %v", gotBody)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", gotBody["messages"])
	}
	stops, _ := gotBody["stop"].([]any)
	if len(stops) != 1 || stops[0] != "END" {
		t.Fatalf("stop = %v", gotBody["stop"])
	}
}

func TestChatAnthropic(t *testing.T) {
	var gotPath, gotKey, gotVersion string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"content":[
				{"type":"thinking","thinking":"reasoning trace"},
				{"type":"text","text":"hello "},
				{"type":"text","text":"world"}
			],
			"stop_reason":"end_turn",
			"usage":{"input_tokens":100,"output_tokens":40,"cache_read_input_tokens":10,"cache_creation_input_tokens":5}
		}`)
	}))
	defer srv.Close()

	v := newPassphraseVault(t, t.TempDir())
	secret := "sk-ant-secret-123456"
	key, err := v.AddKey(AddKeyInput{Provider: "anthropic", Secret: secret, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := v.Chat(context.Background(), key.KeyID, ChatRequest{
		Model:                "claude-sonnet-5.5",
		Messages:             []ChatMessage{{Role: "system", Content: "sys1"}, {Role: "system", Content: "sys2"}, {Role: "user", Content: "hi"}},
		MaxOutputTokens:      1024,
		ThinkingBudgetTokens: 4096,
		StopSequences:        []string{"STOP"},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Text != "hello world" || resp.Reasoning != "reasoning trace" || resp.StopReason != "end_turn" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	want := Usage{InputTokens: 100, OutputTokens: 40, CacheReadTokens: 10, CacheWriteTokens: 5}
	if resp.Usage != want {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, want)
	}
	if gotPath != "/messages" || gotKey != secret || gotVersion != "2023-06-01" {
		t.Fatalf("unexpected request path=%q key=%q version=%q", gotPath, gotKey, gotVersion)
	}
	if gotBody["system"] != "sys1\n\nsys2" || gotBody["max_tokens"] != float64(1024) {
		t.Fatalf("unexpected body: %v", gotBody)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %v", gotBody["messages"])
	}
	th, _ := gotBody["thinking"].(map[string]any)
	if th["type"] != "enabled" || th["budget_tokens"] != float64(4096) {
		t.Fatalf("thinking = %v", gotBody["thinking"])
	}

	// Anthropic requires max_tokens.
	if _, err := v.Chat(context.Background(), key.KeyID, ChatRequest{
		Model:    "claude-sonnet-5.5",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("missing max tokens err = %v", err)
	}
}

func TestChatOpenAIToolCalls(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"choices":[{"message":{"content":null,"tool_calls":[
				{"id":"call_9","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}},
				{"type":"function","function":{"name":"run_command","arguments":""}}
			]},"finish_reason":"tool_calls"}]
		}`)
	}))
	defer srv.Close()

	v := newPassphraseVault(t, t.TempDir())
	key, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-tool-secret-123456", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := v.Chat(context.Background(), key.KeyID, ChatRequest{
		Model: "gpt-x",
		Messages: []ChatMessage{
			{Role: "user", Content: "read a.txt"},
			{Role: "assistant", Content: "", ToolCalls: []ToolCall{{ID: "call_1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.txt"}`)}}},
			{Role: "tool", ToolCallID: "call_1", Content: `{"output":"hi"}`},
		},
		Tools: []ToolDefinition{{
			Name:        "read_file",
			Description: "Read a file.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Provider != "openai" || resp.StopReason != "tool_calls" || resp.Text != "" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].ID != "call_9" || resp.ToolCalls[0].Name != "read_file" || string(resp.ToolCalls[0].Arguments) != `{"path":"a.txt"}` {
		t.Fatalf("tool call 0 = %+v args=%s", resp.ToolCalls[0], resp.ToolCalls[0].Arguments)
	}
	if resp.ToolCalls[1].ID != "call_2" || string(resp.ToolCalls[1].Arguments) != "{}" {
		t.Fatalf("tool call 1 = %+v args=%s", resp.ToolCalls[1], resp.ToolCalls[1].Arguments)
	}

	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", gotBody["messages"])
	}
	assistant := msgs[1].(map[string]any)
	if assistant["role"] != "assistant" || assistant["content"] != nil {
		t.Fatalf("assistant message = %v", assistant)
	}
	reqCalls, _ := assistant["tool_calls"].([]any)
	if len(reqCalls) != 1 {
		t.Fatalf("request tool_calls = %v", assistant["tool_calls"])
	}
	call := reqCalls[0].(map[string]any)
	fn, _ := call["function"].(map[string]any)
	if call["id"] != "call_1" || call["type"] != "function" || fn["name"] != "read_file" || fn["arguments"] != `{"path":"a.txt"}` {
		t.Fatalf("request tool call = %v", call)
	}
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" || toolMsg["content"] != `{"output":"hi"}` {
		t.Fatalf("tool message = %v", toolMsg)
	}
	tools, _ := gotBody["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", gotBody["tools"])
	}
	td := tools[0].(map[string]any)
	if td["type"] != "function" {
		t.Fatalf("tool def = %v", td)
	}
	tdfn := td["function"].(map[string]any)
	params, _ := tdfn["parameters"].(map[string]any)
	if tdfn["name"] != "read_file" || params["type"] != "object" {
		t.Fatalf("tool def function = %v", tdfn)
	}
}

func TestChatOpenAIInvalidToolArguments(t *testing.T) {
	for _, body := range []string{
		`{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"read_file","arguments":"not json"}}]}}]}`,
		`{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"read_file","arguments":"[1,2]"}}]}}]}`,
		`{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"","arguments":"{}"}}]}}]}`,
		`{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"bad name","arguments":"{}"}}]}}]}`,
		`{"choices":[{"message":{"tool_calls":[{"id":"bad id","function":{"name":"read_file","arguments":"{}"}}]}}]}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		v := newPassphraseVault(t, t.TempDir())
		key, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-bad-tool-secret-123456", BaseURL: srv.URL})
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		_, err = v.Chat(context.Background(), key.KeyID, ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
		srv.Close()
		if !errors.Is(err, ErrInvalidProviderResponse) {
			t.Fatalf("body %s err = %v", body, err)
		}
	}
}

func TestChatAnthropicToolCalls(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"content":[
				{"type":"text","text":"let me check"},
				{"type":"tool_use","id":"toolu_1","name":"read_file","input":{"path":"a.txt"}}
			],
			"stop_reason":"tool_use",
			"usage":{"input_tokens":50,"output_tokens":20}
		}`)
	}))
	defer srv.Close()

	v := newPassphraseVault(t, t.TempDir())
	key, err := v.AddKey(AddKeyInput{Provider: "anthropic", Secret: "sk-ant-tool-secret-123456", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := v.Chat(context.Background(), key.KeyID, ChatRequest{
		Model:           "claude-x",
		MaxOutputTokens: 512,
		Messages: []ChatMessage{
			{Role: "user", Content: "read a.txt"},
			{Role: "assistant", Content: "calling", ToolCalls: []ToolCall{{ID: "toolu_0", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.txt"}`)}}},
			{Role: "tool", ToolCallID: "toolu_0", Content: `{"output":"hi"}`},
			{Role: "tool", ToolCallID: "toolu_0", Content: `{"output":"again"}`},
		},
		Tools: []ToolDefinition{{
			Name:        "read_file",
			Description: "Read a file.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Provider != "anthropic" || resp.Text != "let me check" || resp.StopReason != "tool_use" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_1" || resp.ToolCalls[0].Name != "read_file" || string(resp.ToolCalls[0].Arguments) != `{"path":"a.txt"}` {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}

	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", gotBody["messages"])
	}
	assistant := msgs[1].(map[string]any)
	blocks, _ := assistant["content"].([]any)
	if assistant["role"] != "assistant" || len(blocks) != 2 {
		t.Fatalf("assistant message = %v", assistant)
	}
	tu := blocks[1].(map[string]any)
	if tu["type"] != "tool_use" || tu["id"] != "toolu_0" || tu["name"] != "read_file" {
		t.Fatalf("tool_use block = %v", tu)
	}
	input, _ := tu["input"].(map[string]any)
	if input["path"] != "a.txt" {
		t.Fatalf("tool_use input = %v", tu["input"])
	}
	toolMsg := msgs[2].(map[string]any)
	tblocks, _ := toolMsg["content"].([]any)
	if toolMsg["role"] != "user" || len(tblocks) != 2 {
		t.Fatalf("tool result message = %v", toolMsg)
	}
	tr := tblocks[0].(map[string]any)
	if tr["type"] != "tool_result" || tr["tool_use_id"] != "toolu_0" || tr["content"] != `{"output":"hi"}` {
		t.Fatalf("tool_result block = %v", tr)
	}
	tools, _ := gotBody["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", gotBody["tools"])
	}
	at := tools[0].(map[string]any)
	schema, _ := at["input_schema"].(map[string]any)
	if at["name"] != "read_file" || schema["type"] != "object" {
		t.Fatalf("anthropic tool = %v", at)
	}
}

func TestChatToolMessageValidation(t *testing.T) {
	v := newPassphraseVault(t, t.TempDir())
	key, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-val-secret-123456", BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	bad := []ChatRequest{
		{Model: "m", Messages: []ChatMessage{{Role: "tool", Content: "x"}}},
		{Model: "m", Messages: []ChatMessage{{Role: "tool", ToolCallID: "c1", Content: ""}}},
		{Model: "m", Messages: []ChatMessage{{Role: "assistant", Content: ""}}},
		{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi", ToolCallID: "c1"}}},
		{Model: "m", Messages: []ChatMessage{{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`[1]`)}}}}},
		{Model: "m", Messages: []ChatMessage{{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "bad name", Arguments: json.RawMessage(`{}`)}}}}},
		{Model: "m", Messages: []ChatMessage{{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "a", Arguments: json.RawMessage(`{}`)}, {ID: "c1", Name: "b", Arguments: json.RawMessage(`{}`)}}}}},
		{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, Tools: []ToolDefinition{{Name: "a", Parameters: json.RawMessage(`[]`)}}},
		{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, Tools: []ToolDefinition{{Name: "a", Parameters: json.RawMessage(`{}`)}, {Name: "a", Parameters: json.RawMessage(`{}`)}}},
	}
	for i, req := range bad {
		if _, err := v.Chat(context.Background(), key.KeyID, req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("case %d err = %v, want invalid input", i, err)
		}
	}
}

func TestChatErrors(t *testing.T) {
	v := newPassphraseVault(t, t.TempDir())
	ctx := context.Background()

	// Disabled key.
	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srvOK.Close()
	key, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-test-secret-123456", BaseURL: srvOK.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.SetKeyEnabled(key.KeyID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Chat(ctx, key.KeyID, ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}); !errors.Is(err, ErrKeyDisabled) {
		t.Fatalf("disabled key err = %v", err)
	}
	if _, err := v.SetKeyEnabled(key.KeyID, true); err != nil {
		t.Fatal(err)
	}

	// Unsupported adapter.
	gkey, err := v.AddKey(AddKeyInput{Provider: "google-genai", Secret: "gemini-secret-123456"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Chat(ctx, gkey.KeyID, ChatRequest{Model: "gemini-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}); !errors.Is(err, ErrUnsupportedAdapter) {
		t.Fatalf("unsupported adapter err = %v", err)
	}

	// Request validation.
	badTemp := 3.0
	badTopP := 1.5
	cases := []struct {
		name string
		req  ChatRequest
	}{
		{"empty model", ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}},
		{"no messages", ChatRequest{Model: "gpt-x"}},
		{"bad role", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "tool", Content: "hi"}}}},
		{"empty content", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: ""}}}},
		{"bad temperature", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, Temperature: &badTemp}},
		{"bad topP", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, TopP: &badTopP}},
		{"bad effort", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, ReasoningEffort: "extreme"}},
		{"negative tokens", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, MaxOutputTokens: -1}},
		{"too many stops", ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, StopSequences: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}}},
	}
	for _, tc := range cases {
		if _, err := v.Chat(ctx, key.KeyID, tc.req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v, want invalid input", tc.name, err)
		}
	}

	// Provider 401 with error JSON.
	secret := "sk-bad-secret-123456"
	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"Invalid API key","type":"auth_error","code":"invalid_api_key"}}`)
	}))
	defer srv401.Close()
	k401, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: secret, BaseURL: srv401.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.Chat(ctx, k401.KeyID, ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.StatusCode != 401 || pe.Code != "invalid_api_key" || pe.Message != "Invalid API key" {
		t.Fatalf("401 error = %#v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("provider error leaks secret")
	}

	// 500 non-JSON -> ProviderError with no body reflection.
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "internal stack trace "+secret)
	}))
	defer srv500.Close()
	k500, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: secret, BaseURL: srv500.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.Chat(ctx, k500.KeyID, ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	pe = nil
	if !errors.As(err, &pe) || pe.StatusCode != 500 || pe.Message != "" {
		t.Fatalf("500 error = %#v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("500 error leaks secret")
	}

	// Malformed and empty responses.
	for _, body := range []string{"not json", `{"choices":[]}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		k, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: secret, BaseURL: srv.URL})
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		_, err = v.Chat(ctx, k.KeyID, ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
		srv.Close()
		if !errors.Is(err, ErrInvalidProviderResponse) {
			t.Fatalf("body %q err = %v", body, err)
		}
	}

	// Redirects are not followed with credentials.
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()
	kredir, err := v.AddKey(AddKeyInput{Provider: "anthropic", Secret: secret, BaseURL: redirector.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.Chat(ctx, kredir.KeyID, ChatRequest{Model: "claude-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, MaxOutputTokens: 10})
	if !errors.As(err, &pe) || pe.StatusCode != 302 || targetHits != 0 {
		t.Fatalf("redirect err=%#v targetHits=%d", err, targetHits)
	}

	// Provider error text echoing the key or custom header values is redacted.
	echoSecret := "sk-echo-secret-123456"
	echoHeader := "custom-header-secret-value"
	srvEcho := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		body := `{"error":{"message":"Invalid Authorization: Bearer ` + echoSecret + ` and header ` + echoHeader + `","type":"auth_error","code":"` + echoSecret + `"}}`
		_, _ = io.WriteString(w, body)
	}))
	defer srvEcho.Close()
	kecho, err := v.AddKey(AddKeyInput{
		Provider:      "openai-compatible",
		Secret:        echoSecret,
		BaseURL:       srvEcho.URL,
		CustomHeaders: map[string]string{"X-Custom": echoHeader},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.Chat(ctx, kecho.KeyID, ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), echoSecret) || strings.Contains(err.Error(), echoHeader) {
		t.Fatalf("provider error leaks secret/header: %v", err)
	}
	pe = nil
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, "[REDACTED]") || strings.Contains(pe.Code, echoSecret) {
		t.Fatalf("redacted error = %#v", err)
	}

	// Hot rotation: next Chat uses the rotated secret without reopening the vault.
	var expectedSecret = "sk-hot-one-123456"
	srvRot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+expectedSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srvRot.Close()
	krot, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: expectedSecret, BaseURL: srvRot.URL})
	if err != nil {
		t.Fatal(err)
	}
	req := ChatRequest{Model: "gpt-x", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}
	if _, err := v.Chat(ctx, krot.KeyID, req); err != nil {
		t.Fatalf("chat before rotate: %v", err)
	}
	expectedSecret = "sk-hot-two-654321"
	if _, err := v.RotateKey(krot.KeyID, expectedSecret); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Chat(ctx, krot.KeyID, req); err != nil {
		t.Fatalf("chat after rotate: %v", err)
	}
}

func TestChatRetriesTransientStatuses(t *testing.T) {
	oldDelay := chatRetryBaseDelay
	chatRetryBaseDelay = time.Millisecond
	defer func() { chatRetryBaseDelay = oldDelay }()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if hits == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer srv.Close()
	v := newPassphraseVault(t, t.TempDir())
	key, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-retry-secret-123456", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := v.Chat(context.Background(), key.KeyID, ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, MaxOutputTokens: 8})
	if err != nil || resp.Text != "recovered" || hits != 3 {
		t.Fatalf("resp=%+v err=%v hits=%d", resp, err, hits)
	}
	// Exhausted retries return the provider error after 3 attempts.
	badHits := 0
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badHits++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()
	key2, _ := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-retry-secret-123456", BaseURL: bad.URL})
	if _, err := v.Chat(context.Background(), key2.KeyID, ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: "hi"}}, MaxOutputTokens: 8}); err == nil || badHits != 3 {
		t.Fatalf("exhausted err=%v hits=%d", err, badHits)
	}
}

func TestChatHonorsProxyEnv(t *testing.T) {
	if os.Getenv("GG_PROXY_TEST_CHILD") == "1" {
		v, err := New(Options{
			Dir:            os.Getenv("GG_PROXY_TEST_DIR"),
			Keyring:        newFakeKeyring(),
			PassphraseFile: os.Getenv("GG_PROXY_TEST_PASS"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := v.Unlock(nil); err != nil {
			t.Fatal(err)
		}
		key, err := v.AddKey(AddKeyInput{Provider: "openai-compatible", Secret: "sk-proxy-test", BaseURL: "http://provider.invalid/v1"})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := v.Chat(context.Background(), key.KeyID, ChatRequest{
			Model:    "proxy-model",
			Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		if err != nil {
			t.Fatalf("chat through proxy: %v", err)
		}
		if resp.Text != "via proxy" {
			t.Fatalf("text = %q", resp.Text)
		}
		return
	}
	// Proxy env is cached process-wide by net/http, so exercise a fresh process.
	var proxyHits int
	var gotURL string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits++
		gotURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"via proxy"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer proxy.Close()
	dir := t.TempDir()
	pass := dir + string(os.PathSeparator) + "pass"
	if err := os.WriteFile(pass, []byte(testPassphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestChatHonorsProxyEnv$")
	cmd.Env = append(os.Environ(),
		"GG_PROXY_TEST_CHILD=1",
		"GG_PROXY_TEST_DIR="+dir,
		"GG_PROXY_TEST_PASS="+pass,
		"HTTP_PROXY="+proxy.URL,
		"http_proxy="+proxy.URL,
		"NO_PROXY=",
		"no_proxy=",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	if proxyHits != 1 || !strings.Contains(gotURL, "provider.invalid") {
		t.Fatalf("hits=%d url=%q", proxyHits, gotURL)
	}
}
