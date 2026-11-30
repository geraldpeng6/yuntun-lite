package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOpenAIRunStreamsText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("authorization = %q", got)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		if req.Model != "m1" || !req.Stream || len(req.Messages) != 1 || req.Messages[0].Content != "hi" {
			t.Errorf("request = %+v", req)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for _, part := range []string{"Hel", "lo ", "world"} {
			b, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": map[string]any{"content": part}}},
			})
			w.Write(append([]byte("data: "), append(b, '\n', '\n')...))
			fl.Flush()
		}
		w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	p := &OpenAI{BaseURL: srv.URL + "/v1/", Model: "m1", APIKey: "k"}
	var text strings.Builder
	var events int
	err := p.Run(context.Background(), "", "hi", func(ev Event) {
		events++
		if ev.Type != TypeText || ev.Data["role"] != "assistant" {
			t.Fatalf("event = %+v", ev)
		}
		text.WriteString(ev.Data["text"].(string))
	})
	if err != nil {
		t.Fatal(err)
	}
	if text.String() != "Hello world" || events != 3 {
		t.Fatalf("text = %q, events = %d", text.String(), events)
	}
}

func TestOpenAIRunNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom went the model", http.StatusInternalServerError)
	}))
	defer srv.Close()

	p := &OpenAI{BaseURL: srv.URL + "/v1", Model: "m1"}
	err := p.Run(context.Background(), "", "hi", func(Event) {})
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenAIRunCancel(t *testing.T) {
	first := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(`{"choices":[{"delta":{"content":"a"}}]}` + "\n\n"))
		w.(http.Flusher).Flush()
		close(first)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &OpenAI{BaseURL: srv.URL + "/v1", Model: "m1"}
	done := make(chan error, 1)
	go func() {
		done <- p.Run(ctx, "", "hi", func(Event) {})
	}()
	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("no first delta")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop")
	}
}

func TestOpenAIRunRequiresModel(t *testing.T) {
	p := &OpenAI{BaseURL: "http://127.0.0.1:1/v1"}
	if err := p.Run(context.Background(), "", "hi", func(Event) {}); err == nil {
		t.Fatal("empty model accepted")
	}
}
