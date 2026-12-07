package service

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	discordWebhookUserAgent  = "DiscordBot (https://github.com/QuantumNous/new-api, 1.0)"
	discordMaxEmbedTitleRune = 256
	discordMaxEmbedDescRune  = 4096
	webhookErrorBodyLimit    = 512

	discordEmbedColorInfo    = 0x5865F2
	discordEmbedColorSuccess = 0x10B981
	discordEmbedColorWarning = 0xF59E0B
	discordEmbedColorError   = 0xEF4444
)

// WebhookPayload webhook 通知的负载数据
type WebhookPayload struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Values    []any  `json:"values,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

type discordAllowedMentions struct {
	Parse []string `json:"parse"`
}

type discordWebhookEmbed struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Color       int    `json:"color"`
	Timestamp   string `json:"timestamp,omitempty"`
}

type discordWebhookPayload struct {
	Embeds          []discordWebhookEmbed  `json:"embeds"`
	AllowedMentions discordAllowedMentions `json:"allowed_mentions"`
}

// isDiscordWebhookURL reports whether rawURL targets a native Discord JSON webhook endpoint.
func isDiscordWebhookURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "discord.com" && host != "discordapp.com" &&
		!strings.HasSuffix(host, ".discord.com") && !strings.HasSuffix(host, ".discordapp.com") {
		return false
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	lowerPath := strings.ToLower(path)
	if strings.HasSuffix(lowerPath, "/slack") || strings.HasSuffix(lowerPath, "/github") {
		return false
	}
	rest, ok := strings.CutPrefix(path, "/api/")
	if !ok {
		return false
	}
	if strings.HasPrefix(rest, "v") {
		if versionSeg, afterVersion, hasSlash := strings.Cut(rest, "/"); hasSlash && len(versionSeg) > 1 {
			isDigits := true
			for i := 1; i < len(versionSeg); i++ {
				if versionSeg[i] < '0' || versionSeg[i] > '9' {
					isDigits = false
					break
				}
			}
			if isDigits {
				rest = afterVersion
			}
		}
	}
	rest, ok = strings.CutPrefix(rest, "webhooks/")
	if !ok {
		return false
	}
	id, token, hasSlash := strings.Cut(rest, "/")
	return hasSlash && id != "" && token != "" && !strings.Contains(token, "/")
}

func truncateWebhookRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func discordEmbedColor(notifyType string) int {
	if notifyType == dto.NotifyTypeQuotaExceed {
		return discordEmbedColorWarning
	}
	if strings.HasPrefix(notifyType, "channel_") && strings.HasSuffix(notifyType, "_3") {
		return discordEmbedColorError
	}
	if strings.HasPrefix(notifyType, "channel_") && strings.HasSuffix(notifyType, "_1") {
		return discordEmbedColorSuccess
	}
	return discordEmbedColorInfo
}

func buildDiscordWebhookPayload(data dto.Notify, content string, now time.Time) discordWebhookPayload {
	title := truncateWebhookRunes(strings.TrimSpace(data.Title), discordMaxEmbedTitleRune)
	desc := truncateWebhookRunes(strings.TrimSpace(content), discordMaxEmbedDescRune)
	if title == "" && desc == "" {
		desc = "-"
	}
	return discordWebhookPayload{
		Embeds: []discordWebhookEmbed{
			{
				Title:       title,
				Description: desc,
				Color:       discordEmbedColor(data.Type),
				Timestamp:   now.UTC().Format(time.RFC3339),
			},
		},
		AllowedMentions: discordAllowedMentions{Parse: []string{}},
	}
}

// generateSignature 生成 webhook 签名
func generateSignature(secret string, payload []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}

// SendWebhookNotify 发送 webhook 通知
func SendWebhookNotify(webhookURL string, secret string, data dto.Notify) error {
	// 处理占位符
	content := data.Content
	for _, value := range data.Values {
		content = strings.Replace(content, dto.ContentValueParam, fmt.Sprintf("%v", value), 1)
	}

	isDiscord := isDiscordWebhookURL(webhookURL)
	var payload any
	if isDiscord {
		payload = buildDiscordWebhookPayload(data, content, time.Now().UTC())
	} else {
		payload = WebhookPayload{
			Type:      data.Type,
			Title:     data.Title,
			Content:   content,
			Values:    data.Values,
			Timestamp: time.Now().Unix(),
		}
	}

	// 序列化负载
	payloadBytes, err := common.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal webhook payload: %v", err)
	}

	var resp *http.Response

	if system_setting.EnableWorker() {
		// 构建worker请求数据
		workerReq := &WorkerRequest{
			URL:    webhookURL,
			Key:    system_setting.WorkerValidKey,
			Method: http.MethodPost,
			Headers: map[string]string{
				"Content-Type": "application/json",
			},
			Body: payloadBytes,
		}

		if isDiscord {
			workerReq.Headers["User-Agent"] = discordWebhookUserAgent
		} else if secret != "" {
			// 如果有secret，添加签名到headers
			signature := generateSignature(secret, payloadBytes)
			workerReq.Headers["X-Webhook-Signature"] = signature
			workerReq.Headers["Authorization"] = "Bearer " + secret
		}

		resp, err = DoWorkerRequest(workerReq)
		if err != nil {
			return fmt.Errorf("failed to send webhook request through worker: %v", err)
		}
	} else {
		// SSRF防护：验证Webhook URL（非Worker模式）
		if err := ValidateSSRFProtectedFetchURL(webhookURL); err != nil {
			return fmt.Errorf("request reject: %v", err)
		}

		req, err := http.NewRequest(http.MethodPost, webhookURL, bytes.NewBuffer(payloadBytes))
		if err != nil {
			return fmt.Errorf("failed to create webhook request: %v", err)
		}

		// 设置请求头
		req.Header.Set("Content-Type", "application/json")
		if isDiscord {
			req.Header.Set("User-Agent", discordWebhookUserAgent)
		} else if secret != "" {
			// 如果有 secret，生成签名
			signature := generateSignature(secret, payloadBytes)
			req.Header.Set("X-Webhook-Signature", signature)
		}

		// 发送请求
		client := GetSSRFProtectedHTTPClient()
		resp, err = client.Do(req)
		if err != nil {
			return fmt.Errorf("failed to send webhook request: %v", err)
		}
	}
	defer resp.Body.Close()

	// 检查响应状态
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, webhookErrorBodyLimit))
		if detail := strings.TrimSpace(string(errBody)); detail != "" {
			return fmt.Errorf("webhook request failed with status code: %d, body: %s", resp.StatusCode, detail)
		}
		return fmt.Errorf("webhook request failed with status code: %d", resp.StatusCode)
	}

	return nil
}
