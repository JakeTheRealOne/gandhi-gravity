package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	productv1 "github.com/gandhi-gravity/gandhi-gravity/packages/proto/gen/go/product/v1"
	"github.com/gandhi-gravity/gandhi-gravity/packages/proto/gen/go/product/v1/productv1connect"
)

const testCSRF = "test-csrf-token-1234567890"

type csrfInterceptor struct{ token string }

func (i csrfInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if i.token != "" {
			req.Header().Set(CSRFHeader, i.token)
		}
		return next(ctx, req)
	}
}

func (i csrfInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i csrfInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

func newTestServer(t *testing.T, store *Store, csrf string) (*httptest.Server, productv1connect.ConversationServiceClient) {
	t.Helper()
	srv := httptest.NewServer(NewConversationHTTPHandler(store, csrf))
	t.Cleanup(srv.Close)
	client := productv1connect.NewConversationServiceClient(
		srv.Client(),
		srv.URL,
		connect.WithProtoJSON(),
		connect.WithInterceptors(csrfInterceptor{token: csrf}),
	)
	return srv, client
}

func TestConversationServiceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t, dir, newClock())
	project, err := store.CreateProject(CreateProjectInput{Name: "Repo"})
	if err != nil {
		t.Fatal(err)
	}
	_, client := newTestServer(t, store, testCSRF)
	ctx := context.Background()

	createResp, err := client.CreateConversation(ctx, connect.NewRequest(&productv1.CreateConversationRequest{
		ProjectId:      project.ID,
		Title:          "Roadmap",
		Tags:           []string{"plan", "v1"},
		Model:          "openrouter/anthropic/claude-sonnet-5.5",
		ContextCeiling: 512000,
		Prompt:         []*productv1.PromptPart{{Text: "hello "}, {Text: "daemon"}},
	}))
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	conv := createResp.Msg.GetConversation()
	if conv.GetId() == "" || conv.GetMetadata().GetProjectId() != project.ID ||
		conv.GetMetadata().GetModel() != "openrouter/anthropic/claude-sonnet-5.5" ||
		conv.GetMetadata().GetContextCeiling() != 512000 {
		t.Fatalf("unexpected conversation: %+v", conv)
	}
	if conv.GetAnnotations().GetTitle() != "Roadmap" || conv.GetAnnotations().GetTitleLocked() {
		t.Fatalf("unexpected annotations: %+v", conv.GetAnnotations())
	}
	if strings.Join(conv.GetAnnotations().GetTags(), ",") != "plan,v1" {
		t.Fatalf("tags = %v", conv.GetAnnotations().GetTags())
	}
	if conv.GetState().GetRunState() != "idle" || conv.GetMetadata().GetCreatedAt() == "" ||
		conv.GetState().GetUpdateTime() == "" {
		t.Fatalf("unexpected state/metadata: %+v %+v", conv.GetState(), conv.GetMetadata())
	}
	entries, err := store.ReadTranscript(conv.GetId())
	if err != nil || len(entries) != 1 || entries[0].Text != "hello daemon" {
		t.Fatalf("prompt not in transcript: %+v, %v", entries, err)
	}

	// Update: title locks, explicit unlock works, tags replace, archive.
	newTitle := "Locked Title"
	updResp, err := client.UpdateConversation(ctx, connect.NewRequest(&productv1.UpdateConversationRequest{
		ConversationId: conv.GetId(),
		Annotations:    &productv1.UpdateAnnotations{Title: &newTitle},
	}))
	if err != nil {
		t.Fatalf("UpdateConversation: %v", err)
	}
	if updResp.Msg.GetConversation().GetAnnotations().GetTitle() != "Locked Title" ||
		!updResp.Msg.GetConversation().GetAnnotations().GetTitleLocked() {
		t.Fatalf("title edit should lock: %+v", updResp.Msg.GetConversation().GetAnnotations())
	}
	unlock := false
	tags := []string{"only"}
	pinned := true
	archived := true
	updResp, err = client.UpdateConversation(ctx, connect.NewRequest(&productv1.UpdateConversationRequest{
		ConversationId: conv.GetId(),
		Annotations: &productv1.UpdateAnnotations{
			TitleLocked: &unlock,
			Tags:        &productv1.TagList{Tags: tags},
			Pinned:      &pinned,
			Archived:    &archived,
		},
	}))
	if err != nil {
		t.Fatalf("UpdateConversation 2: %v", err)
	}
	ann := updResp.Msg.GetConversation().GetAnnotations()
	if ann.GetTitleLocked() || strings.Join(ann.GetTags(), ",") != "only" || !ann.GetPinned() || !ann.GetArchived() {
		t.Fatalf("unexpected annotations after update: %+v", ann)
	}
	clearTags := []string{}
	_, err = client.UpdateConversation(ctx, connect.NewRequest(&productv1.UpdateConversationRequest{
		ConversationId: conv.GetId(),
		Annotations:    &productv1.UpdateAnnotations{Tags: &productv1.TagList{Tags: clearTags}},
	}))
	if err != nil {
		t.Fatalf("clear tags: %v", err)
	}

	getResp, err := client.GetConversation(ctx, connect.NewRequest(&productv1.GetConversationRequest{ConversationId: conv.GetId()}))
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	if len(getResp.Msg.GetConversation().GetAnnotations().GetTags()) != 0 {
		t.Fatalf("tags not cleared")
	}

	// List defaults to excluding archived; include_archived shows it.
	listResp, err := client.ListConversations(ctx, connect.NewRequest(&productv1.ListConversationsRequest{}))
	if err != nil {
		t.Fatalf("ListConversations: %v", err)
	}
	if len(listResp.Msg.GetConversations()) != 0 {
		t.Fatalf("archived conversation listed by default")
	}
	listResp, err = client.ListConversations(ctx, connect.NewRequest(&productv1.ListConversationsRequest{IncludeArchived: true}))
	if err != nil {
		t.Fatalf("ListConversations includeArchived: %v", err)
	}
	if len(listResp.Msg.GetConversations()) != 1 || listResp.Msg.GetConversations()[0].GetId() != conv.GetId() {
		t.Fatalf("archived conversation missing")
	}

	// Error code mapping.
	_, err = client.GetConversation(ctx, connect.NewRequest(&productv1.GetConversationRequest{
		ConversationId: "00000000-0000-4000-8000-000000000000",
	}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("not found code = %v (%v)", connect.CodeOf(err), err)
	}
	_, err = client.CreateConversation(ctx, connect.NewRequest(&productv1.CreateConversationRequest{
		ProjectId: "00000000-0000-4000-8000-000000000000",
	}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("unknown project code = %v", connect.CodeOf(err))
	}
	_, err = client.CreateConversation(ctx, connect.NewRequest(&productv1.CreateConversationRequest{Model: "invalid-model"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid model code = %v", connect.CodeOf(err))
	}
	_, err = client.UpdateConversation(ctx, connect.NewRequest(&productv1.UpdateConversationRequest{
		ConversationId: conv.GetId(),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("missing annotations code = %v", connect.CodeOf(err))
	}

	// Delete.
	if _, err := client.DeleteConversation(ctx, connect.NewRequest(&productv1.DeleteConversationRequest{ConversationId: conv.GetId()})); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	_, err = client.GetConversation(ctx, connect.NewRequest(&productv1.GetConversationRequest{ConversationId: conv.GetId()}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("get after delete code = %v", connect.CodeOf(err))
	}
}

func TestConversationServiceHeaders(t *testing.T) {
	store := openTestStore(t, t.TempDir(), newClock())
	srv := httptest.NewServer(NewConversationHTTPHandler(store, testCSRF))
	defer srv.Close()
	url := srv.URL + productv1connect.ConversationServiceListConversationsProcedure

	do := func(method string, headers http.Header, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, vals := range headers {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	valid := func() http.Header {
		h := http.Header{}
		h.Set("Content-Type", "application/json")
		h.Set(ProtocolVersionHeader, ProtocolVersion)
		h.Set(CSRFHeader, testCSRF)
		return h
	}

	// Valid raw JSON Connect request.
	resp := do(http.MethodPost, valid(), `{}`)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid request status = %d body=%s", resp.StatusCode, string(body))
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("response content-type = %q", resp.Header.Get("Content-Type"))
	}

	// Missing / wrong CSRF -> 403, before other header checks.
	h := valid()
	h.Del(CSRFHeader)
	if r := do(http.MethodPost, h, `{}`); r.StatusCode != http.StatusForbidden {
		t.Fatalf("missing csrf status = %d", r.StatusCode)
	}
	h = valid()
	h.Set(CSRFHeader, "wrong-token")
	if r := do(http.MethodPost, h, `{}`); r.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong csrf status = %d", r.StatusCode)
	}
	// CSRF checked even when protocol version/content-type are missing.
	if r := do(http.MethodPost, http.Header{}, `{}`); r.StatusCode != http.StatusForbidden {
		t.Fatalf("bare request status = %d", r.StatusCode)
	}

	// Missing / wrong protocol version -> 400.
	h = valid()
	h.Del(ProtocolVersionHeader)
	if r := do(http.MethodPost, h, `{}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing protocol version status = %d", r.StatusCode)
	}
	h = valid()
	h.Set(ProtocolVersionHeader, "2")
	if r := do(http.MethodPost, h, `{}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong protocol version status = %d", r.StatusCode)
	}

	// Wrong / missing content type -> 415.
	h = valid()
	h.Set("Content-Type", "application/proto")
	if r := do(http.MethodPost, h, `{}`); r.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("proto content-type status = %d", r.StatusCode)
	}
	h = valid()
	h.Del("Content-Type")
	if r := do(http.MethodPost, h, `{}`); r.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("missing content-type status = %d", r.StatusCode)
	}

	// Non-POST -> 405.
	h = valid()
	r := do(http.MethodGet, h, "")
	if r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", r.StatusCode)
	}
	if r.Header.Get("Allow") != "POST" {
		t.Fatalf("Allow header = %q", r.Header.Get("Allow"))
	}

	// Handler configured with empty CSRF token rejects everything.
	emptySrv := httptest.NewServer(NewConversationHTTPHandler(store, ""))
	defer emptySrv.Close()
	req, _ := http.NewRequest(http.MethodPost, emptySrv.URL+productv1connect.ConversationServiceListConversationsProcedure, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(ProtocolVersionHeader, ProtocolVersion)
	resp2, err := emptySrv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("empty configured csrf status = %d", resp2.StatusCode)
	}
}

func TestConversationServiceJSONShapeAndSharedClients(t *testing.T) {
	dir := t.TempDir()
	storeA := openTestStore(t, dir, newClock())
	srvA, clientA := newTestServer(t, storeA, testCSRF)
	ctx := context.Background()

	// Raw HTTP call using FSD camelCase JSON fields.
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set(ProtocolVersionHeader, ProtocolVersion)
	h.Set(CSRFHeader, testCSRF)
	req, err := http.NewRequest(http.MethodPost,
		srvA.URL+productv1connect.ConversationServiceCreateConversationProcedure,
		strings.NewReader(`{"title":"Raw JSON","model":"auto","tags":["x"],"contextCeiling":64000,"prompt":[{"text":"raw prompt"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for k, vals := range h {
		req.Header[k] = vals
	}
	resp, err := srvA.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw create status = %d body=%s", resp.StatusCode, string(body))
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("response not JSON: %v body=%s", err, string(body))
	}
	conv, ok := raw["conversation"].(map[string]any)
	if !ok {
		t.Fatalf("missing conversation object: %s", string(body))
	}
	if conv["id"] == "" || conv["annotations"] == nil || conv["metadata"] == nil || conv["state"] == nil {
		t.Fatalf("unexpected JSON shape: %s", string(body))
	}
	meta := conv["metadata"].(map[string]any)
	if meta["model"] != "auto" || meta["contextCeiling"] != float64(64000) || meta["createdAt"] == nil {
		t.Fatalf("unexpected metadata JSON: %v", meta)
	}
	ann := conv["annotations"].(map[string]any)
	if ann["title"] != "Raw JSON" {
		t.Fatalf("unexpected annotations JSON: %v", ann)
	}

	// A second store instance + handler (e.g. CLI client) shares the same store.
	storeB := openTestStore(t, dir, newClock())
	_, clientB := newTestServer(t, storeB, "other-csrf-token")
	id := conv["id"].(string)
	got, err := clientB.GetConversation(ctx, connect.NewRequest(&productv1.GetConversationRequest{ConversationId: id}))
	if err != nil {
		t.Fatalf("second daemon client get: %v", err)
	}
	if got.Msg.GetConversation().GetAnnotations().GetTitle() != "Raw JSON" {
		t.Fatalf("cross-instance title mismatch: %+v", got.Msg.GetConversation())
	}
	list, err := clientB.ListConversations(ctx, connect.NewRequest(&productv1.ListConversationsRequest{}))
	if err != nil {
		t.Fatalf("second daemon client list: %v", err)
	}
	if len(list.Msg.GetConversations()) != 1 {
		t.Fatalf("second daemon list len = %d", len(list.Msg.GetConversations()))
	}
	entries, err := storeB.ReadTranscript(id)
	if err != nil || len(entries) != 1 || entries[0].Text != "raw prompt" {
		t.Fatalf("cross-instance transcript = %+v, %v", entries, err)
	}
	_ = clientA
}
