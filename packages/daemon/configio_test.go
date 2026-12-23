package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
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
