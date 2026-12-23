package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestUpdateJSONFileLockedPreservesAndRecovers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"keep":"yes","n":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- UpdateJSONFile(path, func(doc map[string]json.RawMessage) error {
				var n int
				_ = json.Unmarshal(doc["n"], &n)
				raw, _ := json.Marshal(n + 1)
				doc["n"] = raw
				return nil
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(path)
	var got struct {
		Keep string `json:"keep"`
		N    int    `json:"n"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Keep != "yes" || got.N != 20 {
		t.Fatalf("after concurrent updates = %s err=%v", raw, err)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateJSONFile(path, func(doc map[string]json.RawMessage) error {
		doc["new"] = json.RawMessage(`true`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(path + ".corrupted.*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
}

func TestReconcileConversationCost(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	defer store.Close()
	conv, _ := store.CreateConversation(CreateConversationInput{Title: "c", Model: "openai/m"})
	if _, err := store.RecordUsage(RecordUsageInput{
		ConversationID: conv.ID, Provider: "openai", Model: "openai/m",
		Usage: vault.Usage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 5}, Pricing: PricingPer1M{Input: 10, Output: 20},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE conversations SET input_tokens=0, output_tokens=0, cached_tokens=0, total_usd=0 WHERE id=?`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileCostSummaries(); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetConversation(conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.InputTokens != 100 || got.OutputTokens != 20 || got.CachedTokens != 5 || got.TotalUSD != 0.0014 {
		t.Fatalf("reconciled = %+v", got)
	}
}

func TestSetConversationRunState(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	defer store.Close()
	conv, _ := store.CreateConversation(CreateConversationInput{Title: "c", Model: "auto"})
	if err := store.SetConversationRunState(conv.ID, "running"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetConversation(conv.ID); got.RunState != "running" {
		t.Fatalf("run_state=%q", got.RunState)
	}
	if err := store.SetConversationRunState("00000000-0000-4000-8000-000000000000", "idle"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err=%v", err)
	}
	if err := store.SetConversationRunState(conv.ID, "bad\x00"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad state err=%v", err)
	}
}
