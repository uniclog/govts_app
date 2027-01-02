package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func settings() map[string]string {
	return map[string]string{"token": "123456:" + strings.Repeat("a", 30), "chatId": "@channel", "template": "{user} joined {server}: {time}"}
}
func TestNotificationAndPlainText(t *testing.T) {
	var input invocation
	if err := json.Unmarshal([]byte(`{"apiVersion":2,"action":"deliver","event":{"At":"2027-01-02T10:00:00Z","ServerName":"Server","Participant":{"DisplayName":"<Alice>&"}}}`), &input); err != nil {
		t.Fatal(err)
	}
	input.Settings = settings()
	result := handle(input)
	if !result.OK || result.Request == nil || result.Request.URL != "https://api.telegram.org/bot"+input.Settings["token"]+"/sendMessage" {
		t.Fatalf("request: %+v", result)
	}
	var body map[string]string
	if json.Unmarshal([]byte(result.Request.Body), &body) != nil || body["text"] != "<Alice>& joined Server: 2027-01-02T10:00:00Z" || len(body) != 2 {
		t.Fatalf("plain text: %v", body)
	}
}
func TestSettingsAndResponse(t *testing.T) {
	if !validate(settings()).OK {
		t.Fatal("valid configuration rejected")
	}
	invalid := settings()
	invalid["token"] = "secret"
	if validate(invalid).Error != "invalid_telegram_token" {
		t.Fatal("invalid token accepted")
	}
	var input invocation
	_ = json.Unmarshal([]byte(`{"apiVersion":2,"action":"response","response":{"status":429,"body":"{\"ok\":false,\"error_code\":429,\"parameters\":{\"retry_after\":25}}"}}`), &input)
	if result := handle(input); result.OK || result.Error != "telegram_rate_limited" {
		t.Fatalf("rate limit: %+v", result)
	}
	_ = json.Unmarshal([]byte(`{"apiVersion":2,"action":"response","response":{"status":403,"body":"{\"ok\":false,\"error_code\":403,\"description\":\"secret\"}"}}`), &input)
	if result := handle(input); result.OK || result.Error != "telegram_error_403" || strings.Contains(result.Error, "secret") {
		t.Fatal("permanent failure handling")
	}
	if handle(invocation{APIVersion: 1, Action: "probe"}).OK {
		t.Fatal("unsupported ABI accepted")
	}
}
