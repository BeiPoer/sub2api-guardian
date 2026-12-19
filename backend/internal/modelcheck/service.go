package modelcheck

// This file contains the optional HTTP adapter for the standalone ModelTrace
// service. Keeping the adapter separate lets development builds continue to use
// the bundled scorer when MODELTRACE_URL is empty.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type modelTraceClient struct {
	baseURL string
	http    *http.Client
}

type modelTraceChallenge struct {
	Prompt        string `json:"prompt"`
	ExpectedCount int    `json:"expected_count"`
}

type modelTraceAnalyzeResponse struct {
	Results []struct {
		Model       string  `json:"model"`
		Probability float64 `json:"probability"`
	} `json:"results"`
	Bank struct {
		BuiltAt string `json:"built_at"`
	} `json:"bank"`
	Decision            string  `json:"decision"`
	UnknownProbability  float64 `json:"unknown_probability"`
	RunnerUpCandidate   string  `json:"runner_up_candidate"`
	RunnerUpProbability float64 `json:"runner_up_probability"`
	AcceptedModel       string  `json:"accepted_model"`
	RejectReason        string  `json:"reject_reason_zh"`
}

func newModelTraceClient() *modelTraceClient {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("MODELTRACE_URL")), "/")
	if base == "" {
		return nil
	}
	return &modelTraceClient{baseURL: base, http: &http.Client{Timeout: 30 * time.Second}}
}

func (c *modelTraceClient) post(ctx context.Context, path string, payload any, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ModelTrace 服务不可用：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4097))
		return fmt.Errorf("ModelTrace 返回 HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("ModelTrace 响应无效：%w", err)
	}
	return nil
}

func (c *modelTraceClient) challenges(ctx context.Context) ([]modelTraceChallenge, error) {
	var result struct {
		Challenges []modelTraceChallenge `json:"challenges"`
	}
	// The upstream API uses GET for challenge generation.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/challenges", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ModelTrace 服务不可用：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ModelTrace 生成挑战失败（HTTP %d）", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("ModelTrace 挑战响应无效：%w", err)
	}
	if len(result.Challenges) != 3 {
		return nil, errors.New("ModelTrace 未返回三条挑战")
	}
	for i := range result.Challenges {
		if strings.TrimSpace(result.Challenges[i].Prompt) == "" || result.Challenges[i].ExpectedCount < 1 {
			return nil, fmt.Errorf("ModelTrace 第 %d 条挑战无效", i+1)
		}
	}
	return result.Challenges, nil
}

func (c *modelTraceClient) analyze(ctx context.Context, outputs [][]int) (modelTraceAnalyzeResponse, error) {
	items := make([]map[string]any, len(outputs))
	for i, numbers := range outputs {
		parts := make([]string, len(numbers))
		for j, number := range numbers {
			parts[j] = fmt.Sprintf("%d", number)
		}
		items[i] = map[string]any{"text": strings.Join(parts, " "), "expected_count": len(numbers)}
	}
	var result modelTraceAnalyzeResponse
	err := c.post(ctx, "/api/analyze", map[string]any{"outputs": items, "operating_point": "default"}, &result)
	return result, err
}

func (c *modelTraceClient) models(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/banks", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ModelTrace 指纹库不可用（HTTP %d）", resp.StatusCode)
	}
	var result map[string]struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	models := make([]string, 0, 32)
	seen := make(map[string]bool)
	for _, bank := range result {
		for _, item := range bank.Models {
			if item.ID != "" && !seen[item.ID] {
				models = append(models, item.ID)
				seen[item.ID] = true
			}
		}
	}
	return models, nil
}
