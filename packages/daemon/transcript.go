package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxTranscriptText = 16 << 20
	maxTranscriptLine = maxTranscriptText + (1 << 20)
)

// TranscriptEntry is one JSONL line in brain/<conversation-id>/.system_generated/logs/transcript.jsonl.
type TranscriptEntry struct {
	Index     int    `json:"index"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}

func (s *Store) transcriptPath(id string) string {
	return filepath.Join(s.dataDir, transcriptDir, id, ".system_generated", "logs", "transcript.jsonl")
}

// AppendTranscript appends a message to the conversation's shared JSONL
// transcript and bumps the conversation's updateTime.
// shortcut: transcript index/append assumes O_APPEND writes from a local single writer per conversation; revisit if multiple daemons write the same thread concurrently.
func (s *Store) AppendTranscript(conversationID, role, text string) (TranscriptEntry, error) {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return TranscriptEntry{}, err
	}
	role = strings.ToLower(strings.TrimSpace(role))
	switch role {
	case "user", "assistant", "system", "tool":
	default:
		return TranscriptEntry{}, fmt.Errorf("%w: invalid transcript role", ErrInvalidInput)
	}
	if text == "" || len(text) > maxTranscriptText || !utf8.ValidString(text) {
		return TranscriptEntry{}, fmt.Errorf("%w: invalid transcript text", ErrInvalidInput)
	}
	exists, err := s.conversationExists(id)
	if err != nil {
		return TranscriptEntry{}, err
	}
	if !exists {
		return TranscriptEntry{}, ErrNotFound
	}

	release := s.lockTranscripts()
	defer release()

	path := s.transcriptPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return TranscriptEntry{}, fmt.Errorf("daemon: create transcript directory: %w", err)
	}
	existing, err := readTranscriptFile(path)
	if err != nil {
		return TranscriptEntry{}, err
	}
	now := s.now().UTC()
	entry := TranscriptEntry{
		Index:     len(existing),
		Role:      role,
		Text:      text,
		CreatedAt: now.Format(time.RFC3339Nano),
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return TranscriptEntry{}, err
	}
	line = append(line, '\n')
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return TranscriptEntry{}, fmt.Errorf("daemon: open transcript: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return TranscriptEntry{}, fmt.Errorf("daemon: write transcript: %w", err)
	}
	if err := f.Close(); err != nil {
		return TranscriptEntry{}, fmt.Errorf("daemon: close transcript: %w", err)
	}
	if _, err := s.db.Exec(
		`UPDATE conversations SET updated_at = ?, update_time = ? WHERE id = ?`,
		now.UnixNano(), now.UnixNano(), id,
	); err != nil {
		return TranscriptEntry{}, fmt.Errorf("daemon: update conversation timestamp: %w", err)
	}
	return entry, nil
}

// ReadTranscript returns the ordered JSONL transcript for a conversation.
func (s *Store) ReadTranscript(conversationID string) ([]TranscriptEntry, error) {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return nil, err
	}
	exists, err := s.conversationExists(id)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	release := s.lockTranscripts()
	defer release()
	entries, err := readTranscriptFile(s.transcriptPath(id))
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []TranscriptEntry{}
	}
	return entries, nil
}

func (s *Store) lockTranscripts() func() {
	s.transMu <- struct{}{}
	return func() { <-s.transMu }
}

func readTranscriptFile(path string) ([]TranscriptEntry, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("daemon: open transcript: %w", err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxTranscriptLine)
	entries := make([]TranscriptEntry, 0)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry TranscriptEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, fmt.Errorf("%w: transcript line %d: %v", ErrCorrupt, lineNo, err)
		}
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("daemon: read transcript: %w", err)
	}
	return entries, nil
}
