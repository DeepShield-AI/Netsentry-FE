package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"netsentry/probe/agent/internal/anomaly/mazu"
)

// MazuInferResponse is the server's response to a MAZU window upload.
type MazuInferResponse struct {
	Verdict    string `json:"verdict"`
	Detail     string `json:"detail"`
	TokensUsed int    `json:"tokens_used"`
}

// UploadMazuWindow sends extracted MAZU window features to the server
// for AE+OCSVM inference. The server bills tokens for this operation.
func (c *Client) UploadMazuWindow(ctx context.Context, wd *mazu.WindowData) error {
	if wd == nil {
		return nil
	}

	// Set agent ID
	wd.AgentID = c.cfg.AgentID

	body, err := json.Marshal(wd)
	if err != nil {
		return fmt.Errorf("marshal window data: %w", err)
	}

	url := c.cfg.ServerURL + "/api/v1/mazu/infer"

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", c.cfg.APIKey)
	req.Header.Set("X-Agent-ID", fmt.Sprintf("%d", c.cfg.AgentID))
	req.Header.Set("X-Org-ID", fmt.Sprintf("%d", c.cfg.OrgID))

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("http do: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(respBody))
	}

	return nil
}
