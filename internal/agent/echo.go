package agent

import "context"

// Echo answers every prompt with the prompt itself; it is the dev default.
type Echo struct{}

// Name implements Provider.
func (e *Echo) Name() string { return "echo" }

// Run implements Provider.
func (e *Echo) Run(ctx context.Context, ws, prompt string, emit func(Event)) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": "echo: " + prompt}})
	return nil
}
