package daemon

import "context"

const (
	agentDefaultLocalMaxConcurrency = 1
	agentMaxLocalConcurrencyCap     = 32
)

// defaultLocalGPUGovernor is shared by all agents that do not override
// LocalMaxConcurrency, so concurrent agents in one process serialize local
// GPU requests.
var defaultLocalGPUGovernor = NewLocalGPUGovernor(agentDefaultLocalMaxConcurrency)

// LocalGPUGovernor bounds concurrent requests targeting local GPU runtimes
// (PRD-MOD-002) so multi-agent runs do not thrash VRAM. It is a FIFO channel
// semaphore: waiters are served in arrival order, and Acquire respects ctx.
type LocalGPUGovernor struct {
	slots chan struct{}
}

// NewLocalGPUGovernor creates a governor with the given capacity. Values < 1
// use the default capacity of 1; values above 32 are clamped to 32.
func NewLocalGPUGovernor(maxConcurrency int) *LocalGPUGovernor {
	if maxConcurrency < 1 {
		maxConcurrency = agentDefaultLocalMaxConcurrency
	}
	if maxConcurrency > agentMaxLocalConcurrencyCap {
		maxConcurrency = agentMaxLocalConcurrencyCap
	}
	return &LocalGPUGovernor{slots: make(chan struct{}, maxConcurrency)}
}

// Acquire blocks until a slot is available or ctx is cancelled.
func (g *LocalGPUGovernor) Acquire(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case g.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release frees one previously acquired slot.
func (g *LocalGPUGovernor) Release() {
	<-g.slots
}
