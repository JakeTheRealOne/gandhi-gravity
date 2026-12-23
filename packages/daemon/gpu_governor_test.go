package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

type governedChat struct {
	mu          sync.Mutex
	cur, max    int
	entered     chan string
	release     <-chan struct{}
	blockModels map[string]bool
}

func (c *governedChat) Chat(ctx context.Context, _ string, req vault.ChatRequest) (vault.ChatResponse, error) {
	c.mu.Lock()
	c.cur++
	if c.cur > c.max {
		c.max = c.cur
	}
	block := c.blockModels[req.Model]
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.cur--
		c.mu.Unlock()
	}()
	if c.entered != nil {
		select {
		case c.entered <- req.Model:
		default:
		}
	}
	if block && c.release != nil {
		select {
		case <-c.release:
		case <-ctx.Done():
			return vault.ChatResponse{}, ctx.Err()
		}
	}
	return vault.ChatResponse{Text: "ok", Provider: "ollama"}, nil
}

func (c *governedChat) maxInFlight() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.max
}

func gpuTestAgent(t *testing.T, chat ChatClient, maxConc int) (*Agent, *Store) {
	t.Helper()
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	local := testAgentProfile("ollama/local", "ollama")
	local.ModelSlug = "local-model"
	cloud := testAgentProfile("openai/cloud", "openai")
	cloud.ModelSlug = "cloud-model"
	for _, p := range []ModelProfile{local, cloud} {
		if _, err := reg.Upsert(p); err != nil {
			t.Fatal(err)
		}
	}
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	agent, err := NewAgent(AgentOptions{
		Store:               store,
		Models:              reg,
		Chat:                chat,
		LocalMaxConcurrency: maxConc,
	})
	if err != nil {
		t.Fatal(err)
	}
	return agent, store
}

func TestLocalGPUGovernorSerializesAtOne(t *testing.T) {
	release := make(chan struct{})
	chat := &governedChat{
		entered:     make(chan string, 4),
		release:     release,
		blockModels: map[string]bool{"local-model": true},
	}
	agent, _ := gpuTestAgent(t, chat, 1)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "work", Model: "ollama/local"})
			errs <- err
		}()
	}
	// Wait for the first call to enter the provider.
	<-chat.entered
	// Second turn must stay queued behind the governor.
	select {
	case <-chat.entered:
		t.Fatal("second local call entered while first held the slot")
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("RunTurn: %v", err)
		}
	}
	if got := chat.maxInFlight(); got != 1 {
		t.Fatalf("max in-flight local calls = %d, want 1", got)
	}
}

func TestLocalGPUGovernorAllowsConfiguredConcurrency(t *testing.T) {
	chat := &governedChat{
		entered:     make(chan string, 4),
		blockModels: map[string]bool{"local-model": true},
	}
	release := make(chan struct{})
	chat.release = release
	agent, _ := gpuTestAgent(t, chat, 2)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "work", Model: "ollama/local"})
			errs <- err
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-chat.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("expected two concurrent local calls")
		}
	}
	if got := chat.maxInFlight(); got < 2 {
		t.Fatalf("max in-flight local calls = %d, want >= 2", got)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("RunTurn: %v", err)
		}
	}
}

func TestLocalGPUGovernorCancelWaiterAndCloudUnaffected(t *testing.T) {
	release := make(chan struct{})
	chat := &governedChat{
		entered:     make(chan string, 4),
		release:     release,
		blockModels: map[string]bool{"local-model": true},
	}
	agent, _ := gpuTestAgent(t, chat, 1)

	// Occupy the single local slot.
	localDone := make(chan error, 1)
	go func() {
		_, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "work", Model: "ollama/local"})
		localDone <- err
	}()
	select {
	case model := <-chat.entered:
		if model != "local-model" {
			t.Fatalf("entered model = %q", model)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("local call did not enter provider")
	}

	// A queued waiter is released promptly when its context is cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	waiterDone := make(chan error, 1)
	go func() {
		_, err := agent.RunTurn(ctx, TurnInput{Prompt: "queued", Model: "ollama/local"})
		waiterDone <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-waiterDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled waiter did not return promptly")
	}

	// A non-local provider call is not blocked by the occupied local slot.
	cloudDone := make(chan error, 1)
	go func() {
		_, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "cloud work", Model: "openai/cloud"})
		cloudDone <- err
	}()
	select {
	case err := <-cloudDone:
		if err != nil {
			t.Fatalf("cloud RunTurn: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cloud call was serialized behind local governor")
	}

	close(release)
	if err := <-localDone; err != nil {
		t.Fatalf("local RunTurn: %v", err)
	}
}

func TestLocalMaxConcurrencyValidation(t *testing.T) {
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	chat := &fakeChat{}
	if _, err := NewAgent(AgentOptions{Store: store, Models: reg, Chat: chat, LocalMaxConcurrency: -1}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("negative concurrency err = %v, want ErrInvalidInput", err)
	}
	agent, err := NewAgent(AgentOptions{Store: store, Models: reg, Chat: chat, LocalMaxConcurrency: 100})
	if err != nil {
		t.Fatalf("clamped concurrency rejected: %v", err)
	}
	if cap(agent.localGPU.slots) != agentMaxLocalConcurrencyCap {
		t.Fatalf("clamped capacity = %d, want %d", cap(agent.localGPU.slots), agentMaxLocalConcurrencyCap)
	}
}
