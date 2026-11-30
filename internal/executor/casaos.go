package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// CasaOS talks to the ReCasaOS AppManagement API over its loopback socket. The
// URL and internal secret are runtime files owned by ReCasaOS.
type CasaOS struct {
	urlFile    string
	secretFile string
	client     *http.Client
	poll       time.Duration
	timeout    time.Duration
	busyRetry  int
	retryBase  time.Duration
}

// NewCasaOS returns a CasaOS executor reading the given runtime files.
func NewCasaOS(urlFile, secretFile string) *CasaOS {
	return &CasaOS{
		urlFile:    urlFile,
		secretFile: secretFile,
		client:     &http.Client{Timeout: 30 * time.Second},
		poll:       2 * time.Second,
		timeout:    5 * time.Minute,
		busyRetry:  5,
		retryBase:  500 * time.Millisecond,
	}
}

// Name implements Executor.
func (*CasaOS) Name() string { return "casaos" }

// Install posts the compose file and waits for the app to reach running.
func (c *CasaOS) Install(ctx context.Context, id, compose string) error {
	if strings.TrimSpace(compose) == "" {
		return errors.New("casaos: empty compose")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var resp *http.Response
	for attempt := 0; ; attempt++ {
		var err error
		resp, err = c.do(ctx, http.MethodPost, "/v2/app_management/compose?check_port_conflict=false", []byte(compose), "application/yaml")
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusConflict {
			break
		}
		resp.Body.Close()
		if attempt >= c.busyRetry {
			return fmt.Errorf("casaos: install %s: busy after %d retries", id, c.busyRetry)
		}
		if err := sleep(ctx, c.backoff(attempt)); err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return casaosError(resp)
	}
	return c.waitRunning(ctx, id)
}

// Remove deletes the compose app. purge also deletes its CasaOS config folder.
func (c *CasaOS) Remove(ctx context.Context, id string, purge bool) error {
	path := composePath(id) + "?delete_config_folder=" + strconv.FormatBool(purge)
	resp, err := c.do(ctx, http.MethodDelete, path, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode/100 != 2 {
		return casaosError(resp)
	}
	return nil
}

// Status maps the compose app's state onto the hub's running/error states.
func (c *CasaOS) Status(ctx context.Context, id string) (string, error) {
	state, err := c.appState(ctx, id)
	if err != nil {
		return "", err
	}
	return mapStatus(state), nil
}

func (c *CasaOS) waitRunning(ctx context.Context, id string) error {
	ticker := time.NewTicker(c.poll)
	defer ticker.Stop()
	last := "no status"
	for {
		state, err := c.appState(ctx, id)
		if err != nil {
			last = err.Error()
		} else {
			last = state
			switch strings.ToLower(state) {
			case "running", "created":
				return nil
			case "exited", "dead":
				return fmt.Errorf("casaos: app %s is %s", id, state)
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("casaos: app %s not running after %s: %s", id, c.timeout, last)
		case <-ticker.C:
		}
	}
}

func (c *CasaOS) appState(ctx context.Context, id string) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, composePath(id), nil, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("casaos: app %s: not found", id)
	}
	if resp.StatusCode/100 != 2 {
		return "", casaosError(resp)
	}
	var body struct {
		Data struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("casaos: decode status: %w", err)
	}
	if body.Data.Status == "" {
		return "", fmt.Errorf("casaos: app %s: empty status", id)
	}
	return body.Data.Status, nil
}

func (c *CasaOS) do(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	base, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	secret, err := c.secret()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Internal "+secret)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("casaos: %s %s: %w", method, path, err)
	}
	return resp, nil
}

func (c *CasaOS) baseURL() (string, error) {
	raw, err := os.ReadFile(c.urlFile)
	if err != nil {
		return "", fmt.Errorf("casaos url: %w", err)
	}
	u, err := url.Parse(strings.TrimSpace(string(raw)))
	if err != nil || u.Host == "" || u.Scheme != "http" {
		return "", fmt.Errorf("casaos url %q: want http://loopback[:port]", strings.TrimSpace(string(raw)))
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return "", fmt.Errorf("casaos url %q: not loopback", u.String())
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (c *CasaOS) secret() (string, error) {
	raw, err := os.ReadFile(c.secretFile)
	if err != nil {
		return "", fmt.Errorf("casaos secret: %w", err)
	}
	secret := strings.TrimSpace(string(raw))
	if secret == "" {
		return "", errors.New("casaos secret is empty")
	}
	return secret, nil
}

func (c *CasaOS) backoff(attempt int) time.Duration {
	d := c.retryBase << attempt
	if d <= 0 || d > 8*time.Second {
		return 8 * time.Second
	}
	return d
}

func composePath(id string) string {
	return "/v2/app_management/compose/" + url.PathEscape(id)
}

func casaosError(resp *http.Response) error {
	var body struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<12)).Decode(&body)
	msg := strings.TrimSpace(body.Message)
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("casaos: %s %s: %s", resp.Request.Method, resp.Request.URL.Path, msg)
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
