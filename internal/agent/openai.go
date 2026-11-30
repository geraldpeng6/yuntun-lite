package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// Defaults for an OpenAI-compatible endpoint; ollama serves one on /v1.
const (
	DefaultModelBaseURL = "http://127.0.0.1:11434/v1"
	DefaultModelName    = "qwen3.5:4b"
)

// OpenAI is a Provider for any OpenAI-compatible /chat/completions endpoint,
// streaming server-sent events. ollama is its built-in local backend.
type OpenAI struct {
	BaseURL string
	APIKey  string
	Model   string
	Client  *http.Client
}

// Name implements Provider.
func (o *OpenAI) Name() string { return "openai" }

// NewOpenAI reads the endpoint settings from the environment.
func NewOpenAI() (*OpenAI, error) {
	base := strings.TrimSpace(os.Getenv("YUNTUN_MODEL_BASE_URL"))
	if base == "" {
		base = DefaultModelBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid YUNTUN_MODEL_BASE_URL %q", base)
	}
	model := strings.TrimSpace(os.Getenv("YUNTUN_MODEL_NAME"))
	if model == "" {
		model = DefaultModelName
	}
	return &OpenAI{
		BaseURL: strings.TrimRight(base, "/"),
		APIKey:  strings.TrimSpace(os.Getenv("YUNTUN_MODEL_API_KEY")),
		Model:   model,
	}, nil
}

// chatRequest is the streamed completion body.
type chatRequest struct {
	Model    string        `json:"model"`
	Stream   bool          `json:"stream"`
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatChunk is one SSE record; error chunks carry an OpenAI error object.
type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
}

// Run implements Provider. Text deltas stream to emit; ctx aborts the request.
func (o *OpenAI) Run(ctx context.Context, _ string, prompt string, emit func(Event)) error {
	if o.Model == "" {
		return errors.New("model name is required")
	}
	base := o.BaseURL
	if base == "" {
		base = DefaultModelBaseURL
	}
	body, err := json.Marshal(chatRequest{
		Model:    o.Model,
		Stream:   true,
		Messages: []chatMessage{{Role: "user", Content: prompt}},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if o.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.APIKey)
	}

	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		detail := strings.TrimSpace(string(msg))
		if detail == "" {
			return fmt.Errorf("model endpoint: %s", resp.Status)
		}
		return fmt.Errorf("model endpoint: %s: %s", resp.Status, detail)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return nil
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if msg := rawError(chunk.Error); msg != "" {
			return errors.New(msg)
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content == "" {
				continue
			}
			emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": c.Delta.Content}})
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return ctx.Err()
}
