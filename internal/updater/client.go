package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Client talks to the local root updater over a Unix domain socket.
type Client struct {
	SocketPath string
	HTTPClient *http.Client
}

// NewClient creates a client for the given Unix socket path.
func NewClient(socketPath string) *Client {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = DefaultSocketPath
	}
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		SocketPath: socketPath,
		HTTPClient: &http.Client{
			Transport: transport,
			Timeout:   5 * time.Second,
		},
	}
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return resp, nil
}

func decodeResponse(resp *http.Response, out any) error {
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &payload)
		if payload.Error == "" {
			payload.Error = fmt.Sprintf("updater returned HTTP %d", resp.StatusCode)
		}
		if resp.StatusCode == http.StatusConflict {
			return fmt.Errorf("%w: %s", ErrBusy, payload.Error)
		}
		return errors.New(payload.Error)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode updater response: %w", err)
		}
	}
	return nil
}

// Status fetches the updater's current state.
func (c *Client) Status(ctx context.Context) (State, error) {
	resp, err := c.do(ctx, http.MethodGet, "/status", nil)
	if err != nil {
		return State{}, err
	}
	var st State
	if err := decodeResponse(resp, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// Trigger requests an asynchronous update to versionTag ("latest" or a v-prefixed tag).
func (c *Client) Trigger(ctx context.Context, versionTag string) (State, error) {
	resp, err := c.do(ctx, http.MethodPost, "/update", map[string]string{"version": versionTag})
	if err != nil {
		return State{}, err
	}
	var st State
	if err := decodeResponse(resp, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// Rollback asks the updater to restore the previous binary asynchronously.
func (c *Client) Rollback(ctx context.Context) (State, error) {
	resp, err := c.do(ctx, http.MethodPost, "/rollback", map[string]bool{"confirm": true})
	if err != nil {
		return State{}, err
	}
	var st State
	if err := decodeResponse(resp, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// SetBackupKeep updates the updater's backup retention count.
func (c *Client) SetBackupKeep(ctx context.Context, keep int) (State, error) {
	resp, err := c.do(ctx, http.MethodPut, "/settings", map[string]int{"backup_keep": keep})
	if err != nil {
		return State{}, err
	}
	var st State
	if err := decodeResponse(resp, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// Availability returns connection status and current state for the admin UI.
func (c *Client) Availability(ctx context.Context) Availability {
	if c == nil {
		return Availability{Available: false, Error: "updater client is not configured"}
	}
	st, err := c.Status(ctx)
	if err != nil {
		return Availability{Available: false, Error: err.Error(), State: State{State: StateIdle}}
	}
	return Availability{Available: true, State: st}
}
