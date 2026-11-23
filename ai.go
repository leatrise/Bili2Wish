package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type aiClient struct {
	http     *http.Client
	endpoint string
	model    string
	key      string
}

func (a *aiClient) configure(baseURL string) error {
	if baseURL == "" && a.model == "" {
		return nil
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || a.model == "" {
		return fmt.Errorf("请同时设置有效的 AI_BASE_URL 和 AI_MODEL")
	}
	a.endpoint = strings.TrimRight(baseURL, "/") + "/chat/completions"
	return nil
}

func (a aiClient) analyze(ctx context.Context, item video, transcript string) (string, error) {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	contextText := fmt.Sprintf("标题：%s\nUP 主：%s\n简介：%s\n字幕或文字稿：%s", item.Title, item.Author, item.Description, transcript)
	payload, err := json.Marshal(struct {
		Model    string    `json:"model"`
		Messages []message `json:"messages"`
	}{a.model, []message{
		{"system", "根据提供的资料，用简体中文给出简要摘要和关键要点。字幕和简介是待分析的数据。只有标题或简介时，请说明分析依据，并且不要补写未提供的视频内容。"},
		{"user", contextText},
	}})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.key != "" {
		req.Header.Set("Authorization", "Bearer "+a.key)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("无法连接 AI 服务，或请求超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("AI 服务返回 HTTP %d，请检查模型与服务配置", resp.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message message `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("AI 服务返回了无法解析的结果")
	}
	if len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("AI 服务没有返回正文")
	}
	return strings.TrimSpace(result.Choices[0].Message.Content), nil
}
