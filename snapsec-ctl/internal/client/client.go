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

func (c *Client) DownloadBundle(downloadURL, destPath string, expectedSize int64) error {
	target := downloadURL
	if strings.HasPrefix(downloadURL, "/") {
		target = c.baseURL + downloadURL
	}

	dlClient := &http.Client{Timeout: 60 * time.Minute}
	pw := &progressWriter{
		total:     expectedSize,
		startedAt: time.Now(),
	}

	const maxAttempts = 5
	var downloaded int64

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		c.setAuth(req)
		if downloaded > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", downloaded))
		}

		resp, err := dlClient.Do(req)
		if err != nil {
			if attempt == maxAttempts {
				fmt.Println()
				return err
			}
			time.Sleep(time.Duration(attempt*2) * time.Second)
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return fmt.Errorf("download bundle failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}

		var out *os.File
		if downloaded > 0 && resp.StatusCode == http.StatusPartialContent {
			out, err = os.OpenFile(destPath, os.O_WRONLY|os.O_APPEND, 0o644)
		} else {
			downloaded = 0
			pw.downloaded = 0
			if resp.ContentLength > 0 {
				pw.total = resp.ContentLength
			}
			out, err = os.Create(destPath)
		}
		if err != nil {
			resp.Body.Close()
			return err
		}

		reader := io.TeeReader(resp.Body, pw)
		n, copyErr := io.Copy(out, reader)
		downloaded += n
		closeErr := out.Close()
		resp.Body.Close()

		if copyErr == nil && closeErr == nil {
			pw.finish()
			return nil
		}

		if attempt == maxAttempts {
			fmt.Println()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
		time.Sleep(time.Duration(attempt*2) * time.Second)
	}

	return fmt.Errorf("download bundle failed after %d attempts", maxAttempts)
}

type progressWriter struct {
	total      int64
	downloaded int64
	startedAt  time.Time
	lastPrint  time.Time
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n := len(b)
	p.downloaded += int64(n)
	now := time.Now()
	if now.Sub(p.lastPrint) >= 200*time.Millisecond {
		p.print(now)
		p.lastPrint = now
	}
	return n, nil
}

func (p *progressWriter) finish() {
	p.print(time.Now())
	fmt.Println()
}

func (p *progressWriter) print(now time.Time) {
	elapsed := now.Sub(p.startedAt).Seconds()
	var speedMBs float64
	if elapsed > 0 {
		speedMBs = float64(p.downloaded) / (1024 * 1024) / elapsed
	}
	if p.total > 0 {
		pct := float64(p.downloaded) / float64(p.total) * 100
		if pct > 100 {
			pct = 100
		}
		barWidth := 28
		filled := int(pct / 100 * float64(barWidth))
		if filled > barWidth {
			filled = barWidth
		}
		bar := strings.Repeat("=", filled) + strings.Repeat(" ", barWidth-filled)
		fmt.Printf("\r[%s] %5.1f%% (%s / %s) %.1f MB/s   ", bar, pct, formatBytes(p.downloaded), formatBytes(p.total), speedMBs)
	} else {
		fmt.Printf("\rDownloaded %s (%.1f MB/s)   ", formatBytes(p.downloaded), speedMBs)
	}
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %cB", float64(b)/float64(div), "KMGTPE"[exp])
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
