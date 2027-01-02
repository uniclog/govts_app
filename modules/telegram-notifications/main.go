// Telegram notifications is an independent WASI command. It depends only on
// the standard library and Sonoryx's documented JSON module ABI, not its Go
// internals. This directory can be moved to a separate repository unchanged.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

const apiVersion = 2

type invocation struct {
	APIVersion int               `json:"apiVersion"`
	Action     string            `json:"action"`
	Settings   map[string]string `json:"settings"`
	Event      *struct {
		At          time.Time
		ServerName  string
		Participant struct{ DisplayName string }
	} `json:"event"`
	Response *struct {
		Status       int    `json:"status"`
		Body         string `json:"body"`
		NetworkError bool   `json:"networkError"`
	} `json:"response"`
}
type httpRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}
type result struct {
	APIVersion        int          `json:"apiVersion"`
	OK                bool         `json:"ok"`
	Error             string       `json:"error,omitempty"`
	RetryAfterSeconds int          `json:"retryAfterSeconds,omitempty"`
	Permanent         bool         `json:"permanent,omitempty"`
	Request           *httpRequest `json:"request,omitempty"`
}

var tokenPattern = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,128}$`)
var chatPattern = regexp.MustCompile(`^(@[A-Za-z][A-Za-z0-9_]{4,31}|-?[1-9][0-9]{0,19})$`)

func failure(code string, permanent bool) result {
	return result{APIVersion: apiVersion, Error: code, Permanent: permanent}
}
func validate(settings map[string]string) result {
	if !tokenPattern.MatchString(settings["token"]) {
		return failure("invalid_telegram_token", true)
	}
	if !chatPattern.MatchString(settings["chatId"]) {
		return failure("invalid_telegram_chat", true)
	}
	if strings.TrimSpace(settings["template"]) == "" || len(settings["template"]) > 1000 {
		return failure("invalid_module_settings", true)
	}
	return result{APIVersion: apiVersion, OK: true}
}
func handle(input invocation) result {
	if input.APIVersion != apiVersion {
		return failure("unsupported_module_api", true)
	}
	switch input.Action {
	case "probe":
		return result{APIVersion: apiVersion, OK: true}
	case "validate":
		return validate(input.Settings)
	case "deliver", "test":
		if valid := validate(input.Settings); !valid.OK {
			return valid
		}
		text := "Sonoryx: Telegram notifications are configured."
		if input.Action == "deliver" {
			if input.Event == nil {
				return failure("module_event_required", true)
			}
			text = strings.NewReplacer("{user}", input.Event.Participant.DisplayName, "{server}", input.Event.ServerName, "{time}", input.Event.At.UTC().Format(time.RFC3339)).Replace(input.Settings["template"])
		}
		runes := []rune(text)
		if len(runes) > 4096 {
			text = string(runes[:4096])
		}
		body, _ := json.Marshal(map[string]string{"chat_id": input.Settings["chatId"], "text": text})
		return result{APIVersion: apiVersion, OK: true, Request: &httpRequest{Method: "POST", URL: "https://api.telegram.org/bot" + input.Settings["token"] + "/sendMessage", Headers: map[string]string{"Content-Type": "application/json"}, Body: string(body)}}
	case "response":
		if input.Response == nil || input.Response.NetworkError {
			return failure("telegram_unavailable", false)
		}
		var response struct {
			OK         bool `json:"ok"`
			ErrorCode  int  `json:"error_code"`
			Parameters struct {
				RetryAfter int `json:"retry_after"`
			} `json:"parameters"`
		}
		if json.Unmarshal([]byte(input.Response.Body), &response) != nil {
			return failure("telegram_invalid_response", false)
		}
		if input.Response.Status == 200 && response.OK {
			return result{APIVersion: apiVersion, OK: true}
		}
		code := input.Response.Status
		if response.ErrorCode != 0 {
			code = response.ErrorCode
		}
		if code == 429 {
			r := failure("telegram_rate_limited", false)
			r.RetryAfterSeconds = max(1, min(response.Parameters.RetryAfter, 3600))
			return r
		}
		return failure(fmt.Sprintf("telegram_error_%d", code), code >= 400 && code < 500)
	default:
		return failure("unknown_module_action", true)
	}
}
func main() {
	var input invocation
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 256<<10))
	output := failure("module_input_invalid", true)
	if decoder.Decode(&input) == nil {
		output = handle(input)
	}
	_ = json.NewEncoder(os.Stdout).Encode(output)
}
