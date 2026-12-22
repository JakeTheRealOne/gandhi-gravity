package daemon

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"mime"
	"net/http"
	"time"

	"connectrpc.com/connect"
	productv1 "github.com/gandhi-gravity/gandhi-gravity/packages/proto/gen/go/product/v1"
	"github.com/gandhi-gravity/gandhi-gravity/packages/proto/gen/go/product/v1/productv1connect"
)

const (
	CSRFHeader            = "x-gandhi-csrf-token"
	ProtocolVersionHeader = "Connect-Protocol-Version"
	ProtocolVersion       = "1"
)

// ConversationService implements product.v1.ConversationService over the
// shared local store.
type ConversationService struct {
	store *Store
	productv1connect.UnimplementedConversationServiceHandler
}

func NewConversationService(store *Store) *ConversationService {
	return &ConversationService{store: store}
}

func (s *ConversationService) CreateConversation(ctx context.Context, req *connect.Request[productv1.CreateConversationRequest]) (*connect.Response[productv1.CreateConversationResponse], error) {
	m := req.Msg
	prompt := make([]string, 0, len(m.GetPrompt()))
	for _, part := range m.GetPrompt() {
		if part != nil {
			prompt = append(prompt, part.GetText())
		}
	}
	conv, err := s.store.CreateConversation(CreateConversationInput{
		ProjectID:            m.GetProjectId(),
		EnvironmentID:        m.GetEnvironmentId(),
		Title:                m.GetTitle(),
		TitleLocked:          m.GetTitleLocked(),
		Tags:                 m.GetTags(),
		Model:                m.GetModel(),
		ContextCeiling:       int64(m.GetContextCeiling()),
		Prompt:               prompt,
		ParentConversationID: m.GetParentConversationId(),
	})
	if err != nil {
		return nil, mapStoreError(err)
	}
	return connect.NewResponse(&productv1.CreateConversationResponse{
		Conversation: conversationToProto(conv),
	}), nil
}

func (s *ConversationService) ListConversations(ctx context.Context, req *connect.Request[productv1.ListConversationsRequest]) (*connect.Response[productv1.ListConversationsResponse], error) {
	m := req.Msg
	out, err := s.store.ListConversations(ListConversationsInput{
		PageSize:             m.GetPageSize(),
		PageToken:            m.GetPageToken(),
		ProjectID:            m.GetProjectId(),
		ParentConversationID: m.ParentConversationId,
		Tags:                 m.GetTags(),
		IncludeArchived:      m.GetIncludeArchived(),
	})
	if err != nil {
		return nil, mapStoreError(err)
	}
	convs := make([]*productv1.Conversation, 0, len(out.Conversations))
	for _, c := range out.Conversations {
		convs = append(convs, conversationToProto(c))
	}
	return connect.NewResponse(&productv1.ListConversationsResponse{
		Conversations: convs,
		NextPageToken: out.NextPageToken,
	}), nil
}

func (s *ConversationService) GetConversation(ctx context.Context, req *connect.Request[productv1.GetConversationRequest]) (*connect.Response[productv1.GetConversationResponse], error) {
	conv, err := s.store.GetConversation(req.Msg.GetConversationId())
	if err != nil {
		return nil, mapStoreError(err)
	}
	return connect.NewResponse(&productv1.GetConversationResponse{
		Conversation: conversationToProto(conv),
	}), nil
}

func (s *ConversationService) UpdateConversation(ctx context.Context, req *connect.Request[productv1.UpdateConversationRequest]) (*connect.Response[productv1.UpdateConversationResponse], error) {
	m := req.Msg
	var upd UpdateAnnotations
	if ann := m.GetAnnotations(); ann != nil {
		upd.Title = ann.Title
		upd.TitleLocked = ann.TitleLocked
		if ann.Tags != nil {
			tags := append([]string{}, ann.Tags.GetTags()...)
			upd.Tags = &tags
		}
		upd.Archived = ann.Archived
		upd.Pinned = ann.Pinned
		upd.Starred = ann.Starred
		upd.ConversationGroupID = ann.ConversationGroupId
	}
	conv, err := s.store.UpdateConversation(m.GetConversationId(), upd)
	if err != nil {
		return nil, mapStoreError(err)
	}
	return connect.NewResponse(&productv1.UpdateConversationResponse{
		Conversation: conversationToProto(conv),
	}), nil
}

func (s *ConversationService) DeleteConversation(ctx context.Context, req *connect.Request[productv1.DeleteConversationRequest]) (*connect.Response[productv1.DeleteConversationResponse], error) {
	if err := s.store.DeleteConversation(req.Msg.GetConversationId()); err != nil {
		return nil, mapStoreError(err)
	}
	return connect.NewResponse(&productv1.DeleteConversationResponse{}), nil
}

// NewConversationHTTPHandler returns the CSRF-protected Connect HTTP+JSON
// handler for ConversationService (FSD §1.2). Every request must be POST with
// application/json, Connect-Protocol-Version: 1, and x-gandhi-csrf-token
// matching csrfToken (constant-time).
func NewConversationHTTPHandler(store *Store, csrfToken string) http.Handler {
	path, handler := productv1connect.NewConversationServiceHandler(NewConversationService(store))
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	tokenHash := sha256.Sum256([]byte(csrfToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		gotHash := sha256.Sum256([]byte(r.Header.Get(CSRFHeader)))
		if csrfToken == "" || subtle.ConstantTimeCompare(gotHash[:], tokenHash[:]) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Header.Get(ProtocolVersionHeader) != ProtocolVersion {
			http.Error(w, "missing or unsupported Connect-Protocol-Version", http.StatusBadRequest)
			return
		}
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func mapStoreError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrProjectNotFound), errors.Is(err, ErrParentNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, ErrInvalidInput):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		return connect.NewError(connect.CodeInternal, errors.New("internal store error"))
	}
}

func conversationToProto(c Conversation) *productv1.Conversation {
	tags := c.Tags
	if tags == nil {
		tags = []string{}
	}
	return &productv1.Conversation{
		Id: c.ID,
		Metadata: &productv1.ConversationMetadata{
			ProjectId:            c.ProjectID,
			EnvironmentId:        c.EnvironmentID,
			ParentConversationId: c.ParentConversationID,
			Model:                c.Model,
			ContextCeiling:       int32(c.ContextCeiling),
			CreatedAt:            formatTime(c.CreatedAt),
			UpdatedAt:            formatTime(c.UpdatedAt),
		},
		Annotations: &productv1.ConversationAnnotations{
			Title:               c.Title,
			TitleLocked:         c.TitleLocked,
			Tags:                tags,
			Archived:            c.Archived,
			Pinned:              c.Pinned,
			Starred:             c.Starred,
			ConversationGroupId: c.ConversationGroupID,
		},
		CostSummary: &productv1.CostSummary{
			InputTokens:  c.InputTokens,
			OutputTokens: c.OutputTokens,
			CachedTokens: c.CachedTokens,
			TotalUsd:     c.TotalUSD,
		},
		State: &productv1.ConversationState{
			Summary:         c.Summary,
			RunState:        c.RunState,
			CheckpointCount: c.CheckpointCount,
			UpdateTime:      formatTime(c.UpdateTime),
		},
	}
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
