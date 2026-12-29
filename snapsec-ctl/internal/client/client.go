package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

type apiEnvelope[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type ReleaseMeta struct {
	Version       string `json:"version"`
	Channel       string `json:"channel"`
	FileName      string `json:"fileName"`
	FileSizeBytes int64  `json:"fileSizeBytes"`
	SHA256        string `json:"sha256"`
	Notes         string `json:"notes"`
	DownloadURL   string `json:"downloadUrl"`
	CreatedAt     string `json:"createdAt"`
}

type InstanceAction struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	Payload   map[string]any `json:"payload"`
	CreatedAt string         `json:"createdAt"`
}

type HeartbeatResponse struct {
	InstanceID     string           `json:"instanceId,omitempty"`
	LicenseStatus  string           `json:"licenseStatus,omitempty"`
	Revoked        bool             `json:"revoked,omitempty"`
	PendingLicense map[string]any   `json:"pendingLicense,omitempty"`
	PendingActions []InstanceAction `json:"pendingActions,omitempty"`
}

func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *Client) PullRelease(channel, version string) (*ReleaseMeta, error) {
	q := url.Values{}
	if channel != "" {
		q.Set("channel", channel)
	}
	if version != "" {
		q.Set("version", version)
	}
	endpoint := fmt.Sprintf("%s/admin/api/v1/releases/pull?%s", c.baseURL, q.Encode())
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.setAuth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("pull release failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var env apiEnvelope[ReleaseMeta]
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("invalid release metadata response: %w", err)
	}
	return &env.Data, nil
}

func (c *Client) DownloadBundle(downloadURL, destPath string) error {
	target := downloadURL
	if strings.HasPrefix(downloadURL, "/") {
		target = c.baseURL + downloadURL
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	c.setAuth(req)

	dlClient := &http.Client{Timeout: 30 * time.Minute}
	resp, err := dlClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("download bundle failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, resp.Body); err != nil {
		return err
	}
	return out.Close()
}

func (c *Client) SendHeartbeat(meta map[string]any) (*HeartbeatResponse, error) {
	payload := map[string]any{"meta": meta}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/admin/api/v1/instances/heartbeat", c.baseURL)
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.setAuth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("heartbeat failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var env apiEnvelope[HeartbeatResponse]
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("invalid heartbeat response: %w", err)
	}
	return &env.Data, nil
}

func (c *Client) ReportActionResult(actionID, status string, result map[string]any, errorMessage string) error {
	payload := map[string]any{
		"status":       status,
		"result":       result,
		"errorMessage": errorMessage,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/admin/api/v1/instances/actions/%s/result", c.baseURL, url.PathEscape(actionID))
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.setAuth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("report action result failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *Client) setAuth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}
