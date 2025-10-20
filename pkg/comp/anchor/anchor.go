package anchor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type Client struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

type AnchorRequest struct {
	SHA256 string `json:"sha256"`
	Meta   map[string]interface{} `json:"meta,omitempty"`
}

type AnchorResponse struct {
	AnchorRef string `json:"anchor_ref"`
	BlockHash string `json:"block_hash,omitempty"`
	TxID      string `json:"tx_id,omitempty"`
}

func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: baseURL,
		apiKey:  apiKey,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *Client) AnchorHash(ctx context.Context, sha256Hash string, meta map[string]interface{}) (string, error) {
	if c.baseURL == "" {
		return "", fmt.Errorf("TrustMesh URL not configured")
	}

	req := AnchorRequest{
		SHA256: sha256Hash,
		Meta:   meta,
	}

	jsonData, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/v1/anchors", bytes.NewReader(jsonData))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("anchor request failed with status: %d", resp.StatusCode)
	}

	var anchorResp AnchorResponse
	if err := json.NewDecoder(resp.Body).Decode(&anchorResp); err != nil {
		return "", fmt.Errorf("failed to decode response: %w", err)
	}

	return anchorResp.AnchorRef, nil
}

func (c *Client) VerifyAnchor(ctx context.Context, anchorRef string) (bool, error) {
	if c.baseURL == "" {
		return false, fmt.Errorf("TrustMesh URL not configured")
	}

	httpReq, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/v1/anchors/"+anchorRef, nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}

	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return false, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK, nil
}